package main

// Remote control over HTTP for Stream Deck, Bitfocus Companion, OBS scripts and others, one port for everything:
//   /api/tally  the commands of CameraTally TX; only taken while the tally source is "HTTP commands" (httpTally)
//   /api/talk   microphone and listening of the talkback; without a command it only tells the state
//
// The port is always open, whatever the tally source is. Who may send:
//   password set    everybody who sends it (?key=... or Authorization: Bearer ...), from the whole network
//   no password     /api/talk only from this PC, so that nobody in the network can open the microphone;
//                   /api/tally from every device in the network, as CameraTally TX does it
// The port is only opened towards the network when one of these needs it. Web pages in a browser may never send.

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fastvideoreceiver/talkback"
)

type remoteSetup struct {
	off     bool
	port    int
	network bool
}

type remoteServer struct {
	webPort int // of the interface, never usable here
	change  chan struct{}
	quit    chan struct{}
	done    chan struct{}

	mu    sync.Mutex
	want  remoteSetup
	key   string
	tally *httpTally // nil = the tally comes from somewhere else
	talk  *talkback.Engine
	ok    bool
	text  string
	news  func() // the state of the port has changed
}

func newRemoteServer() *remoteServer {
	return &remoteServer{text: "starting", change: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
}

func (s *remoteServer) set(c ControlConfig) {
	s.mu.Lock()
	s.want, s.key = remoteSetup{c.RemoteOff, c.HTTPPort, c.HTTPKey != "" || c.sourceInUse() == "http"}, c.HTTPKey
	s.mu.Unlock()
	select {
	case s.change <- struct{}{}:
	default:
	}
}

func (s *remoteServer) stop() { close(s.quit); <-s.done }

func (s *remoteServer) state() (ok bool, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ok, s.text
}

func (s *remoteServer) tell(ok bool, text string) {
	s.mu.Lock()
	changed := ok != s.ok || text != s.text
	s.ok, s.text = ok, text
	news := s.news
	s.mu.Unlock()
	if changed {
		log.Printf("remote control: %s", text)
		if news != nil {
			news()
		}
	}
}

// run keeps the port open as it is wanted.
func (s *remoteServer) run() {
	defer close(s.done)
	for {
		s.mu.Lock()
		want := s.want
		s.mu.Unlock()
		var srv *http.Server
		ended := make(chan struct{})
		if want.off {
			s.tell(false, "switched off")
		} else if ln, err := s.listen(want); err != nil {
			s.tell(false, err.Error())
			time.AfterFunc(time.Second, func() { close(ended) }) // try again
		} else {
			from := "only for this PC"
			if want.network {
				from = "for the network"
			}
			s.tell(true, fmt.Sprintf("open on TCP %d, %s", want.port, from))
			srv = &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second,
				IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10}
			go func() { srv.Serve(ln); close(ended) }()
		}
		for again := false; !again; {
			select {
			case <-s.quit:
				if srv != nil {
					srv.Close()
				}
				return
			case <-ended:
				again = true
			case <-s.change:
				s.mu.Lock()
				again = s.want != want
				s.mu.Unlock()
			}
		}
		if srv != nil {
			srv.Close()
			<-ended
		}
	}
}

func (s *remoteServer) listen(want remoteSetup) (net.Listener, error) {
	if want.port == s.webPort {
		return nil, fmt.Errorf("TCP %d is the port of this interface, choose another one", want.port)
	}
	host := "127.0.0.1"
	if want.network {
		host = ""
	}
	// Exclusive: otherwise Windows lets two programs open the same port, and one of them never hears anything.
	const soExclusiveAddrUse = ^4
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, soExclusiveAddrUse, 1)
		}); e != nil {
			return e
		}
		return err
	}}
	ln, err := lc.Listen(context.Background(), "tcp", net.JoinHostPort(host, strconv.Itoa(want.port)))
	if err != nil {
		return nil, fmt.Errorf("TCP %d could not be opened: another program uses it or Windows has reserved it, choose another one", want.port)
	}
	return ln, nil
}

func (s *remoteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mu.Lock()
	key, tally, talk := s.key, s.tally, s.talk
	s.mu.Unlock()
	path := strings.TrimSuffix(r.URL.Path, "/")
	if path != "/api/tally" && path != "/api/talk" {
		http.Error(w, "use /api/tally or /api/talk, see Help in the window Remote control", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}
	if key != "" {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			got = r.URL.Query().Get("key")
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(key)) != 1 {
			http.Error(w, "wrong password: add key=... to the address", http.StatusUnauthorized)
			return
		}
	} else {
		// A page somewhere in a browser, not a controller. An address typed into the browser says "none".
		if site := r.Header.Get("Sec-Fetch-Site"); r.Header.Get("Origin") != "" || (site != "" && site != "none") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if from, err := netip.ParseAddrPort(r.RemoteAddr); path == "/api/talk" && (err != nil || !from.Addr().Unmap().IsLoopback()) {
			http.Error(w, "without a password the talkback only takes commands from its own PC", http.StatusForbidden)
			return
		}
	}
	if path == "/api/tally" {
		if tally == nil {
			http.Error(w, "the tally comes from somewhere else: choose HTTP commands as tally source", http.StatusConflict)
			return
		}
		tally.ServeHTTP(w, r)
		return
	}
	if talk == nil {
		http.Error(w, "starting", http.StatusServiceUnavailable)
		return
	}
	serveTalk(w, r, talk)
}

const listenStep = 2 // dB of listen=up and listen=down

// serveTalk: mic=on|off|toggle (with max=<seconds>), listen=on|off|toggle|up|down. Everything is checked before
// anything is changed.
func serveTalk(w http.ResponseWriter, r *http.Request, e *talkback.Engine) {
	q := r.URL.Query()
	bad := func(text string) { http.Error(w, text, http.StatusBadRequest) }
	mic, listen := strings.ToLower(q.Get("mic")), strings.ToLower(q.Get("listen"))
	switch mic {
	case "on", "off", "toggle":
	default:
		if q.Has("mic") {
			bad("use mic=on, off or toggle")
			return
		}
	}
	switch listen {
	case "on", "off", "toggle", "up", "down":
	default:
		if q.Has("listen") {
			bad("use listen=on, off, toggle, up or down")
			return
		}
	}
	var most time.Duration
	if q.Has("max") {
		n, err := strconv.Atoi(q.Get("max"))
		if err != nil || n < 1 || n > 3600 || (mic != "on" && mic != "toggle") {
			bad("use max=1 to 3600 (seconds) together with mic=on")
			return
		}
		most = time.Duration(n) * time.Second
	}
	if mic != "" {
		if e.Config().Off && mic != "off" {
			http.Error(w, "the talkback is switched off in General setup", http.StatusConflict)
			return
		}
		if e.Config().In.None() && mic != "off" {
			http.Error(w, "no microphone is chosen in the window Talkback", http.StatusConflict)
			return
		}
		e.Mic(func(open bool) bool { return mic == "on" || (mic == "toggle" && !open) }, most)
	}
	if listen != "" {
		e.Listen(func(on bool, db float64) (bool, float64) {
			switch listen {
			case "up":
				db += listenStep
			case "down":
				db -= listenStep
			case "toggle":
				on = !on
			default:
				on = listen == "on"
			}
			return on, db
		})
	}
	st := e.Status()
	word := func(chosen, on bool) string {
		return map[bool]string{true: map[bool]string{true: "on", false: "off"}[on], false: "none"}[chosen]
	}
	writeJSON(w, map[string]any{
		"mic":             word(!st.Config.Off && !st.Config.In.None(), !st.Config.Muted),
		"listen":          word(!st.Config.Off && !st.Config.Out.None(), !st.Config.ListenOff),
		"listen_db":       st.Config.OutDB,
		"sending":         st.Sending && !st.Config.Muted, // somebody in the studio can hear it
		"studio_speaking": st.Talking && (st.Open[0] || st.Open[1]),
	})
}

// httpSession is the tally source "HTTP commands": it takes them from the port of the remote control.
func httpSession(ctx context.Context, s *remoteServer, tell report) error {
	news := make(chan struct{}, 1)
	poke := func() {
		select {
		case news <- struct{}{}:
		default:
		}
	}
	h := &httpTally{in: inputTally{}, news: poke}
	s.mu.Lock()
	s.tally, s.news = h, poke
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.tally, s.news = nil, nil
		s.mu.Unlock()
	}()
	for {
		ok, text := s.state()
		tell(ok, "commands: "+text, h.inputs())
		select {
		case <-ctx.Done():
			return errors.New("ended")
		case <-news:
		}
	}
}
