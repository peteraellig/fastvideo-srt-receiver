package main

// Second way of the tally, next to the data channel of SRT Bridge: straight to the tally server (tally.fastvideo.ch),
// which brings it to the ETH boxes of FastVideo Tally and to phones. This program calls out on TCP 443, so no port is
// open and SRT Bridge has nothing to do with it. Protocol: package wire, the same as in Z:\Projects\fastvideo_tally;
// the session is taken over from engine.go there. The server always takes 16 cameras, 5 to 16 stay off.
//
// ETH boxes and displays are set up by USB with FastVideo Tally; here only the code of a box is entered. The server
// gives a box to the first control room that asks for it: while FastVideo Tally runs with the same box, it is "taken".

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"fastvideoreceiver/wire"
)

// builtinLink is the link of our tally server, set by build.ps1, never in the source.
var builtinLink = ""

const (
	serverHolds = 3 * time.Second // from then on a connection counts
	serverWrite = 2 * time.Second
)

// TallyBox is an ETH box in a studio.
type TallyBox struct {
	Code string `json:"code"` // its number and secret at once
	Name string `json:"name"`
}

func cut(s string, most int) string {
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(len(r), most)])
}

// tidyBoxes checks the list and gives every box a name.
func tidyBoxes(list []TallyBox) ([]TallyBox, error) {
	out := []TallyBox{}
	for _, b := range list {
		code, ok := wire.ParseCode(b.Code)
		if !ok {
			return nil, errors.New("the code of an ETH box has 12 letters and digits, for example K7M4-2PXQ-9HTB")
		}
		if slices.ContainsFunc(out, func(x TallyBox) bool { return x.Code == code }) {
			return nil, errors.New("this ETH box is in the list already")
		}
		out = append(out, TallyBox{code, cut(b.Name, 30)})
	}
	if len(out) > wire.MaxBoards {
		return nil, errors.New("at most 16 ETH boxes")
	}
	for i := range out {
		for n := 1; out[i].Name == ""; n++ {
			try := "Studio " + strconv.Itoa(n)
			if !slices.ContainsFunc(out, func(x TallyBox) bool { return x.Name == try }) {
				out[i].Name = try
			}
		}
	}
	return out, nil
}

type tallyServer struct {
	id   string
	link string
	kick chan struct{}

	cancel context.CancelFunc // only used by set and stop, which are called one at a time
	done   chan struct{}

	mu       sync.Mutex
	hello    wire.Hello
	helloDue bool
	seq      uint32
	valid    bool
	states   [wire.Cameras]byte
	online   bool
	text     string
	logged   string
	fails    int
	boxes    map[string]wire.Board
	watch    string
	viewers  int
}

func newTallyServer() *tallyServer {
	return &tallyServer{id: wire.NewCode() + wire.NewCode(), link: builtinLink, kick: make(chan struct{}, 1), boxes: map[string]wire.Board{}, text: "off"}
}

// set takes over the settings and connects or disconnects.
func (s *tallyServer) set(c ControlConfig) {
	h := wire.Hello{ID: s.id, Codes: []string{}, Watch: c.Phone, Owner: c.Owner, Names: []string{}}
	for _, b := range c.Boxes {
		h.Codes = append(h.Codes, b.Code)
	}
	for i, n := range c.Names {
		if n = cut(n, 20); n == "Camera "+strconv.Itoa(i+1) {
			n = "" // the phone writes that itself
		}
		h.Names = append(h.Names, n)
	}
	s.mu.Lock()
	if !slices.Equal(h.Codes, s.hello.Codes) || !slices.Equal(h.Names, s.hello.Names) || h.Watch != s.hello.Watch || h.Owner != s.hello.Owner {
		s.helloDue = true
	}
	s.hello = h
	for code := range s.boxes {
		if !slices.Contains(h.Codes, code) {
			delete(s.boxes, code)
		}
	}
	s.mu.Unlock()
	if !c.ServerOn {
		s.stop()
		return
	}
	s.poke()
	if s.cancel != nil {
		return
	}
	l, err := wire.ParseLink(s.link)
	if err != nil {
		s.say(false, "this build has no link to the tally server")
		return
	}
	s.say(false, "calling the tally server")
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	go func() { defer close(s.done); s.run(ctx, l) }()
}

func (s *tallyServer) stop() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel = nil
	}
	s.say(false, "off")
	s.mu.Lock()
	s.logged, s.fails = "", 0
	s.mu.Unlock()
}

// tally is the present state of the cameras; it never waits.
func (s *tallyServer) tally(valid bool, states [cameras]byte) {
	var all [wire.Cameras]byte
	copy(all[:], states[:])
	s.mu.Lock()
	news := valid != s.valid || all != s.states
	s.valid, s.states = valid, all
	s.mu.Unlock()
	if news {
		s.poke()
	}
}

func (s *tallyServer) poke() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *tallyServer) say(online bool, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.online, s.text = online, text
	if !online {
		clear(s.boxes)
		s.watch, s.viewers = "", 0
	}
}

// note: a server that takes the call and ends it at once must not fill the log. So "connected" is written when the
// connection holds, and the same failure once.
func (s *tallyServer) note(text string, cause error) {
	s.mu.Lock()
	same, fails := s.logged == text, s.fails
	if text == "connected" {
		s.fails = 0
	} else if s.fails++; same {
		s.mu.Unlock()
		return
	}
	s.logged = text
	s.mu.Unlock()
	switch {
	case text == "connected" && fails > 1:
		log.Printf("tally server: connected, after %d failures", fails)
	case cause != nil:
		log.Printf("tally server: %s (%v)", text, cause)
	default:
		log.Printf("tally server: %s", text)
	}
}

func (s *tallyServer) run(ctx context.Context, l wire.Link) {
	wait := time.Duration(0)
	for {
		began := time.Now()
		stood, err := s.session(ctx, l)
		if ctx.Err() != nil {
			return
		}
		s.say(false, "tally server: "+err.Error())
		var f *wire.Failure
		if errors.As(err, &f) {
			s.note(f.Text, f.Cause)
		} else {
			s.note(err.Error(), nil)
		}
		// A connection that held is replaced at once; attempts that fail wait a little longer each time.
		if stood && time.Since(began) > serverHolds {
			wait = 0
		} else {
			wait = min(max(2*wait, 250*time.Millisecond), 2*time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (s *tallyServer) session(ctx context.Context, l wire.Link) (stood bool, err error) {
	c, err := wire.Dial(ctx, l, "/control", nil)
	if err != nil {
		return false, err
	}
	ctx, end := context.WithCancel(ctx)
	defer end()
	c.SetReadLimit(64 << 10)
	s.mu.Lock()
	s.helloDue = true
	s.mu.Unlock()
	s.say(true, "connected to the tally server")
	held := time.AfterFunc(serverHolds, func() { s.note("connected", nil) })
	defer held.Stop()

	var readErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer end()
		for {
			r, cancel := context.WithTimeout(ctx, wire.Silence)
			t, p, err := c.Read(r)
			late := r.Err() != nil && ctx.Err() == nil
			cancel()
			if err != nil {
				if readErr = err; late {
					readErr = errors.New("nothing came for a while")
				}
				return
			}
			if t == websocket.MessageText {
				s.got(p)
			}
		}
	}()
	send := func(t websocket.MessageType, b []byte) error {
		w, cancel := context.WithTimeout(ctx, serverWrite)
		defer cancel()
		return c.Write(w, t, b)
	}
	tick := time.NewTicker(wire.Repeat)
	defer tick.Stop()
	for err == nil {
		hello, frame := s.next()
		if hello != nil {
			err = send(websocket.MessageText, hello)
		}
		if err == nil {
			err = send(websocket.MessageBinary, frame)
		}
		if err != nil {
			break
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-tick.C:
		case <-s.kick:
		}
	}
	end()
	c.CloseNow()
	<-done
	if readErr != nil {
		err = readErr
	}
	return true, &wire.Failure{Text: "the connection was interrupted, calling again", Cause: err}
}

// next is what goes to the server now: the tally, and before it the boxes when they have changed.
func (s *tallyServer) next() (hello, frame []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.helloDue {
		s.helloDue = false
		hello, _ = json.Marshal(s.hello)
	}
	s.seq++
	frame = wire.EncodeTally(s.seq, s.valid, s.states)
	wire.SplitOutputs(frame) // four cameras: outputs 1-4 of the box program, 5-8 preview
	return hello, frame
}

func (s *tallyServer) got(p []byte) {
	var st wire.Status
	if json.Unmarshal(p, &st) != nil {
		return
	}
	joined := false
	s.mu.Lock()
	s.watch, s.viewers = st.Watch, st.Viewers
	for _, b := range st.Boards {
		if !slices.Contains(s.hello.Codes, b.Code) {
			continue
		}
		old := s.boxes[b.Code]
		joined = joined || b.State == "online" && (old.State != "online" || old.Since != b.Since)
		if old.State != b.State {
			log.Printf("ETH box %s...: %s", b.Code[:4], b.State)
		}
		s.boxes[b.Code] = b
	}
	s.mu.Unlock()
	if joined {
		s.poke() // it gets the whole tally at once, not only with the next second
	}
}

// ServerState is what the window shows.
type ServerState struct {
	Online  bool       `json:"online"`
	Text    string     `json:"text"`
	Boxes   []BoxState `json:"boxes"`   // in the order of the settings
	Address string     `json:"address"` // page for phones, without the number
	Phone   string     `json:"phone"`   // "online", "taken", "" = not known
	Viewers int        `json:"viewers"`
}

type BoxState struct {
	State    string         `json:"state"`    // "online", "offline", "taken", "unknown"
	Displays []wire.Display `json:"displays"` // null: the box does not tell
}

func (s *tallyServer) state() ServerState {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := ServerState{Online: s.online, Text: s.text, Boxes: []BoxState{}, Phone: s.watch, Viewers: s.viewers, Address: s.address()}
	for _, code := range s.hello.Codes {
		b, ok := s.boxes[code]
		if !ok {
			b.State = "unknown"
		}
		v.Boxes = append(v.Boxes, BoxState{b.State, b.Displays})
	}
	return v
}

// address is the server as one types it into a browser.
func (s *tallyServer) address() string {
	l, err := wire.ParseLink(s.link)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(l.Host, ":443")
}

// ---- taking over from FastVideo Tally on this computer

func tallyProgramFile() string {
	return filepath.Join(os.Getenv("APPDATA"), "FastVideoTally", "control.json")
}

// takeOver adds the boxes of FastVideo Tally, and its number for phones, so that the QR codes in use stay good.
func (c *ControlConfig) takeOver(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return errors.New("FastVideo Tally has no settings on this computer")
	}
	var from struct {
		Boards []TallyBox `json:"boards"`
		Phone  string     `json:"phone"`
		Owner  string     `json:"owner"`
	}
	if json.Unmarshal(b, &from) != nil {
		return errors.New("the settings of FastVideo Tally could not be read")
	}
	for _, x := range from.Boards {
		code, ok := wire.ParseCode(x.Code)
		if ok && !slices.ContainsFunc(c.Boxes, func(y TallyBox) bool { return y.Code == code }) {
			c.Boxes = append(c.Boxes, x)
		}
	}
	if n, ok := wire.ParseNumber(from.Phone); ok && len(n) == 8 && len(from.Owner) == 24 {
		c.Phone, c.Owner = n, from.Owner
	}
	return nil
}
