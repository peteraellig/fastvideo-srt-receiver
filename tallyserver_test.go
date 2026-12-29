package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"fastvideoreceiver/usbtally"
	"fastvideoreceiver/wire"
)

const testCode = "K7M42PXQ9HTB"

// fakeBridge stands in for the tally server: it keeps what the control room says and tells that its box is there.
type fakeBridge struct {
	mu     sync.Mutex
	hello  wire.Hello
	frame  []byte
	calls  int
	conn   *websocket.Conn
	server *httptest.Server
	link   string
}

func newFakeBridge(t *testing.T) *fakeBridge {
	b := &fakeBridge{}
	b.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/control" || r.Header.Get("Authorization") != "Bearer 0123456789abcdef" {
			http.Error(w, "wrong key", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		b.mu.Lock()
		b.calls++
		b.conn = c
		b.mu.Unlock()
		for {
			typ, p, err := c.Read(context.Background())
			if err != nil {
				return
			}
			b.mu.Lock()
			if typ == websocket.MessageText {
				b.hello = wire.Hello{}
				json.Unmarshal(p, &b.hello)
				st := wire.Status{Watch: "online", Viewers: 2}
				for _, code := range b.hello.Codes {
					st.Boards = append(st.Boards, wire.Board{Code: code, State: "online", Since: 5, Displays: []wire.Display{{Chip: "A", Camera: 2, Battery: 80}}})
				}
				answer, _ := json.Marshal(st)
				c.Write(context.Background(), websocket.MessageText, answer)
			} else {
				b.frame = p
				c.Write(context.Background(), websocket.MessageBinary, []byte{'K'})
			}
			b.mu.Unlock()
		}
	}))
	t.Cleanup(b.server.Close)
	sum := sha256.Sum256(b.server.Certificate().Raw)
	b.link = "fvtally://" + b.server.Listener.Addr().String() + "/?key=0123456789abcdef&fp=" + hex.EncodeToString(sum[:])
	return b
}

func (b *fakeBridge) tally() (valid bool, first [cameras]byte, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, valid, all, ok := wire.DecodeTally(b.frame)
	copy(first[:], all[:])
	return valid, first, ok
}

func within(t *testing.T, what string, limit time.Duration, f func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("not within %s: %s", limit, what)
}

// The tally goes to the server although the way over SRT Bridge is switched off, and comes back after a break.
func TestTallyServer(t *testing.T) {
	b := newFakeBridge(t)
	c := newControlRoom(filepath.Join(t.TempDir(), "control.json"))
	c.server.link = b.link
	c.cfg.HTTPPort = freePort(t)
	c.start()
	defer c.stop()
	put := func(f func(*ControlConfig)) {
		t.Helper()
		next := c.config()
		f(&next)
		if err := c.set(next); err != nil {
			t.Fatal(err)
		}
	}
	if b.calls != 0 || c.state().Server.Text != "off" {
		t.Fatal("switched off, it must not call")
	}
	put(func(n *ControlConfig) {
		n.ServerOn, n.RemoteOff, n.Source = true, false, "http"
		n.Boxes, n.Names[1] = []TallyBox{{Code: "k7m4-2pxq-9htb"}}, "Crane"
	})
	within(t, "box online", 5*time.Second, func() bool {
		s := c.state().Server
		return s.Online && len(s.Boxes) == 1 && s.Boxes[0].State == "online" && s.Phone == "online" && s.Viewers == 2 && s.Boxes[0].Displays[0].Battery == 80
	})
	cfg := c.config()
	b.mu.Lock()
	h := b.hello
	b.mu.Unlock()
	if !slices.Equal(h.Codes, []string{testCode}) || h.Watch != cfg.Phone || h.Owner != cfg.Owner || !slices.Equal(h.Names, []string{"", "Crane", "", ""}) || cfg.Boxes[0].Name != "Studio 1" {
		t.Fatalf("%+v", h)
	}
	command := func(q string) {
		t.Helper()
		w := httptest.NewRecorder()
		c.remote.ServeHTTP(w, httptest.NewRequest("GET", "/api/tally?"+q, nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	command("pgm=1&prv=2,9")
	is := func(want [cameras]byte) func() bool {
		return func() bool { valid, got, ok := b.tally(); return ok && valid && got == want }
	}
	within(t, "tally at the server", time.Second, is([cameras]byte{wire.Program, wire.Preview}))
	b.mu.Lock()
	split, more := b.frame[2]&2 != 0, slices.ContainsFunc(b.frame[8+cameras:], func(s byte) bool { return s != 0 })
	b.mu.Unlock()
	if !split || more {
		t.Fatal("four cameras: outputs 5-8 are preview, cameras 5-16 are off", split, more)
	}
	b.mu.Lock()
	b.conn.CloseNow()
	b.mu.Unlock()
	command("pgm=2&off=1")
	within(t, "tally after a break", 5*time.Second, is([cameras]byte{0, wire.Program}))

	// Switching the way to the sender on and off leaves this one alone.
	b.mu.Lock()
	calls := b.calls
	b.mu.Unlock()
	link := "srtdata://127.0.0.1:1/?key=topsecret&fp=" + strings.Repeat("ab", 32)
	put(func(n *ControlConfig) { n.Off, n.Link = false, link })
	put(func(n *ControlConfig) { n.Off = true })
	time.Sleep(200 * time.Millisecond)
	if b.mu.Lock(); b.calls != calls || !c.ok {
		t.Fatal("the connection to the tally server or the mixer was disturbed")
	}
	b.mu.Unlock()
	put(func(n *ControlConfig) { n.ServerOn = false })
	if s := c.state(); s.Server.Online || s.SourceOK || len(s.Server.Boxes) != 1 || s.Server.Boxes[0].State != "unknown" {
		t.Fatalf("%+v", s)
	}
}

func TestTallyServerSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.json")
	c := newControlRoom(path)
	mux := http.NewServeMux()
	c.handlers(mux)
	c.cfg.HTTPPort = freePort(t)
	c.start()
	defer c.stop()
	call := func(method, url, body string) (int, string) {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	next := c.config()
	next.Boxes = []TallyBox{{Code: testCode, Name: "Bern"}}
	if err := c.set(next); err != nil {
		t.Fatal(err)
	}
	before := c.config()
	// A request that does not name the new fields leaves them; the secret of the number never comes out.
	code, body := call("PUT", "/api/control", `{"keep_link":true,"source":"none","tsl_port":8900,"tsl_first":1,"http_port":8894,"off":true,"remote_off":true}`)
	if now := c.config(); code != 200 || !slices.Equal(now.Boxes, before.Boxes) || now.Phone != before.Phone || now.Owner != before.Owner || strings.Contains(body, now.Owner) {
		t.Fatal(code, body)
	}
	if !strings.Contains(body, "K7M4-2PXQ-9HTB") {
		t.Fatal("the window shows the code in groups", body)
	}
	for _, bad := range []string{`[{"code":"K7M4"}]`, `[{"code":"` + testCode + `"},{"code":"` + testCode + `"}]`} {
		if code, _ := call("PUT", "/api/control", `{"keep_link":true,"source":"none","tsl_port":8900,"tsl_first":1,"http_port":8894,"off":true,"remote_off":true,"boxes":`+bad+`}`); code != 400 {
			t.Fatal("accepted", bad)
		}
	}
	if code, _ = call("POST", "/api/control/phone", "{}"); code != 200 || c.config().Phone == before.Phone || c.config().Owner != before.Owner {
		t.Fatal("no new number", code)
	}
	again := newControlRoom(path).config()
	if now := c.config(); again.Phone != now.Phone || again.Owner != now.Owner || !slices.Equal(again.Boxes, now.Boxes) {
		t.Fatalf("after a restart: %+v", again)
	}

	// From FastVideo Tally: its boxes in addition, its number instead of ours.
	from := filepath.Join(dir, "tally.json")
	os.WriteFile(from, []byte(`{"phone":"ABCD2345","owner":"ABCDEFGHJKLMABCDEFGHJKLM","boards":[{"code":"`+testCode+`","name":"x"},{"code":"ZZZZZZZZZZZZ","name":"Zug"},{"code":"bad"}]}`), 0o600)
	if err := again.takeOver(from); err != nil || again.validate() != nil {
		t.Fatal(err)
	}
	if again.Phone != "ABCD2345" || !slices.Equal(again.Boxes, []TallyBox{{testCode, "Bern"}, {"ZZZZZZZZZZZZ", "Zug"}}) {
		t.Fatalf("%+v", again)
	}
	if again.takeOver(filepath.Join(dir, "none.json")) == nil {
		t.Fatal("nothing to take over")
	}
}

// boxPort is an ETH box on USB; other = a device that does not answer.
type boxPort struct {
	mu     sync.Mutex
	levels string
	out    []byte
	other  bool
	gone   bool
}

func (p *boxPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if string(b) == "DI\n" && !p.other {
		p.out = append(p.out, "FVB di levels="+p.levels+"\r\n"...)
	}
	return len(b), nil
}

func (p *boxPort) Read(b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return 0, errors.New("gone")
	}
	n := copy(b, p.out)
	p.out = p.out[n:]
	return n, nil
}
func (p *boxPort) Close() error          { return nil }
func (p *boxPort) Lines(_, _ bool) error { return nil }

func TestDigitalInputs(t *testing.T) {
	t.Parallel()
	box, other := &boxPort{levels: "01110111"}, &boxPort{other: true}
	asked := 0
	c := newContacts()
	c.list = func() ([]usbtally.Found, error) {
		return []usbtally.Found{{Port: "COM9", Chip: "M5-1"}, {Port: "COM1", Chip: "1"}, {Port: "COM2", Chip: "2"}}, nil
	}
	c.dial = func(port string) (usbtally.Port, error) {
		switch port {
		case "COM1":
			asked++
			return other, nil
		case "COM2":
			return box, nil
		}
		t.Error("asked", port)
		return nil, errors.New("no")
	}
	var o told
	ctx, end := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		again(ctx, o.tell, func(tell report) error { return c.session(ctx, "low", tell) })
	}()
	o.until(t, "contacts", 5*time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{1: onProgram | onPreview}) })
	box.mu.Lock()
	box.levels = "10111111"
	box.mu.Unlock()
	o.until(t, "cut", time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{2: onProgram}) })
	box.mu.Lock()
	box.gone = true
	box.mu.Unlock()
	o.until(t, "box gone", 3*time.Second, func(ok bool, in inputTally) bool { return !ok && len(in) == 0 })
	end()
	<-done
	if asked == 0 || asked > contactsTries {
		t.Fatal("the silent device was asked", asked)
	}
}

// A lost packet of the ATEM is neither skipped nor confirmed.
func TestAtemOrder(t *testing.T) {
	var o atemOrder
	for _, k := range []struct {
		packet        uint16
		take, confirm bool
	}{{1, true, true}, {2, true, true}, {4, false, false}, {3, true, true}, {4, true, true}, {4, false, true}, {2, false, true}} {
		if take, confirm := o.next(k.packet); take != k.take || confirm != k.confirm {
			t.Fatal(k, take, confirm)
		}
	}
}
