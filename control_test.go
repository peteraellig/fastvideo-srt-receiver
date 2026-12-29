package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fastvideoreceiver/datalink"
)

func freePort(t *testing.T) int { // not 8894: the installed program may be running
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func same(a, b inputTally) bool { return maps.Equal(a, b) }

func TestParseVmixTally(t *testing.T) {
	in, ok := parseVmixTally("TALLY OK 01200\r\n")
	if !ok || !same(in, inputTally{2: onProgram, 3: onPreview}) {
		t.Fatal(in, ok)
	}
	if _, ok := parseVmixTally("VERSION OK 30.0.0.1\r\n"); ok {
		t.Fatal("not a tally line")
	}
}

func atemCommand(name string, payload ...byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, uint16(8+len(payload)))
	return append(append(append(b, 0, 0), name...), payload...)
}

func TestParseAtem(t *testing.T) {
	s := atemState{in: inputTally{}}
	b := append(atemCommand("PrgI", 0, 0, 0, 3), atemCommand("PrvI", 0, 0, 0, 1)...)
	if !s.parse(b) || !same(s.in, inputTally{3: onProgram, 1: onPreview}) {
		t.Fatal(s.in)
	}
	if s.parse(atemCommand("PrgI", 1, 0, 0, 2)) {
		t.Fatal("M/E 2 taken for M/E 1")
	}
	if !s.parse(atemCommand("TlIn", 0, 4, 0, 1, 2, 1)) || !same(s.in, inputTally{2: 1, 3: 2, 4: 1}) {
		t.Fatal(s.in)
	}
	if s.parse(atemCommand("PrgI", 0, 0, 0, 1)) {
		t.Fatal("TlIn knows more than PrgI")
	}
	s.parse([]byte{0, 200, 0, 0}) // cut off: no panic
}

func tsl5(displays ...[2]uint16) []byte {
	le := binary.LittleEndian
	b := []byte{0, 0, 0, 0, 0, 0}
	for _, d := range displays {
		b = le.AppendUint16(b, d[0])
		b = le.AppendUint16(b, d[1])
		b = le.AppendUint16(b, 3)
		b = append(b, "CAM"...)
	}
	le.PutUint16(b, uint16(len(b)-2))
	return b
}

func TestParseTSL5(t *testing.T) {
	in := inputTally{}
	if !parseTSL5(tsl5([2]uint16{1, 0b01}, [2]uint16{2, 0b100000}, [2]uint16{3, 0}), 1, in) || !same(in, inputTally{1: onProgram, 2: onPreview}) {
		t.Fatal(in)
	}
	// A packet about one display leaves the others as they are.
	parseTSL5(append([]byte{0xFE, 0x02}, tsl5([2]uint16{3, 0b1100})...), 1, in)
	if !same(in, inputTally{1: onProgram, 2: onPreview, 3: onProgram | onPreview}) {
		t.Fatal(in)
	}
	in = inputTally{}
	if parseTSL5(tsl5([2]uint16{0, 1}), 1, in) || !parseTSL5(tsl5([2]uint16{0, 1}), 0, in) || !same(in, inputTally{1: onProgram}) {
		t.Fatal("counting from 0", in)
	}
	whole := tsl5([2]uint16{1, 1}, [2]uint16{2, 2})
	for n := range whole { // cut off anywhere: no panic
		parseTSL5(whole[:n], 1, inputTally{})
	}
}

func TestHTTPTally(t *testing.T) {
	var in inputTally
	h := &httpTally{in: inputTally{}, news: func() {}}
	s := newRemoteServer()
	s.tally = h
	get := func(url string, hdr ...string) int {
		r := httptest.NewRequest("GET", url, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		in = h.inputs()
		return w.Code
	}
	for _, c := range []struct {
		url  string
		want inputTally
	}{
		{"/api/tally?pgm=1&prv=2", inputTally{1: 1, 2: 2}},
		{"/api/tally?pgm=2&off=1", inputTally{2: 1}},
		{"/api/tally?cam=3&state=preview", inputTally{2: 1, 3: 2}},
		{"/api/tally?pgm=1&off=2,3,4,5,6,7,8", inputTally{1: 1}},
		{"/api/tally?clear=all", inputTally{}},
	} {
		if code := get(c.url); code != 200 || !same(in, c.want) {
			t.Errorf("%s: %d %v", c.url, code, in)
		}
	}
	for _, bad := range []string{"/api/tally", "/api/tally?pgm=x", "/api/tally?pgm=17", "/api/tally?cam=1&state=blue"} {
		if code := get(bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code := get("/api/tally?pgm=1", "Origin", "http://example.com"); code != 403 {
		t.Errorf("a web page may send commands: %d", code)
	}
	s.key = "secret"
	if a, b, c := get("/api/tally?pgm=1"), get("/api/tally?pgm=1&key=secret"), get("/api/tally?pgm=1", "Authorization", "Bearer secret"); a != 401 || b != 200 || c != 200 {
		t.Errorf("key: %d %d %d", a, b, c)
	}
}

type told struct {
	mu   sync.Mutex
	ok   bool
	text string
	in   inputTally
	lost int // how often the mixer was gone
}

func (o *told) tell(ok bool, text string, in inputTally) {
	o.mu.Lock()
	if o.ok && !ok {
		o.lost++
	}
	o.ok, o.text, o.in = ok, text, in
	o.mu.Unlock()
}

func (o *told) until(t *testing.T, what string, limit time.Duration, f func(ok bool, in inputTally) bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		o.mu.Lock()
		good := f(o.ok, o.in)
		o.mu.Unlock()
		if good {
			return
		}
	}
	t.Fatalf("not within %s: %s (%v %q %v)", limit, what, o.ok, o.text, o.in)
}

// A stand-in for vMix that goes away and comes back.
func TestVmixSource(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	serve := func(ln net.Listener, tally string) net.Conn {
		c, err := ln.Accept()
		if err != nil {
			return nil
		}
		fmt.Fprint(c, "VERSION OK 30.0.0.1\r\n")
		go func() {
			for r := bufio.NewScanner(c); r.Scan(); {
				if r.Text() == "TALLY" {
					fmt.Fprintf(c, "TALLY OK %s\r\n", tally)
				}
			}
		}()
		return c
	}
	first := make(chan net.Conn, 1)
	go func() { first <- serve(ln, "0010") }()
	var o told
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { runSource(ctx, ControlConfig{Source: "vmix", VmixAddr: addr}, nil, o.tell); close(done) }()
	o.until(t, "tally from vMix", 3*time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{3: 1}) })
	(<-first).Close()
	ln.Close()
	o.until(t, "vMix gone", 3*time.Second, func(ok bool, in inputTally) bool { return !ok && len(in) == 0 })
	if ln, err = net.Listen("tcp", addr); err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go serve(ln, "2100")
	o.until(t, "vMix back", 5*time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{1: 2, 2: 1}) })
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the source does not stop")
	}
}

// A stand-in for an ATEM that restarts: it only talks after a greeting. CameraTally TX never greeted again.
func TestAtemRestart(t *testing.T) {
	t.Parallel()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	var mu sync.Mutex
	input, greeted, silent := byte(1), 0, false
	go func() {
		b := make([]byte, 100)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			mu.Lock()
			if n == 20 && b[0]>>3 == atemHello && !silent {
				greeted++
				pc.WriteTo(atemHeader(atemHello, 20, 0x53ab, 0), from)
			} else if n == 12 && b[9] == 3 {
				p := atemHeader(atemAckRequest, 12, 0x8001, 0)
				p = append(p, atemCommand("TlIn", 0, 2, input&1, input>>1&1)...)
				binary.BigEndian.PutUint16(p, atemAckRequest<<11|uint16(len(p)))
				pc.WriteTo(p, from)
			}
			mu.Unlock()
		}
	}()
	var o told
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runSource(ctx, ControlConfig{Source: "atem", AtemAddr: pc.LocalAddr().String()}, nil, o.tell)
	o.until(t, "tally from the ATEM", 3*time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{1: 1}) })
	mu.Lock()
	input = 2 // after the restart the other input is on
	mu.Unlock()
	// A connection that held is replaced at once, so "gone" only lasts for a moment.
	o.until(t, "silence noticed", 5*time.Second, func(bool, inputTally) bool { return o.lost > 0 })
	o.until(t, "tally after the restart", 5*time.Second, func(ok bool, in inputTally) bool { return ok && same(in, inputTally{2: 1}) })
	mu.Lock()
	defer mu.Unlock()
	if greeted < 2 {
		t.Fatal("no new greeting")
	}
}

func TestControlSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.json")
	c := newControlRoom(path)
	link := "srtdata://127.0.0.1:1/?key=topsecret&fp=" + strings.Repeat("ab", 32)
	mux := http.NewServeMux()
	c.handlers(mux)
	free, err := net.Listen("tcp", "127.0.0.1:0") // not 8894: the installed program may be running
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(free.Addr().(*net.TCPAddr).Port)
	free.Close()
	c.cfg.HTTPPort, _ = strconv.Atoi(port)
	c.start()
	put := func(body string) (int, string) {
		r := httptest.NewRequest("PUT", "/api/control", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	rest := `"source":"none","tsl_port":8900,"tsl_first":1,"http_port":` + port + `,"names":["A","B","C","D"],"inputs":[[1,7,1],[2],[],[4]]`
	code, body := put(`{"link":"` + link + `",` + rest + `}`)
	if code != 200 || strings.Contains(body, "topsecret") || !strings.Contains(body, `"bridge":"127.0.0.1:1"`) {
		t.Fatal(code, body)
	}
	if code, body = put(`{"keep_link":true,` + rest + `}`); code != 200 || c.config().Link != link {
		t.Fatal("the link was not kept", code, body)
	}
	if code, _ = put(`{"link":"nonsense",` + rest + `}`); code != 400 {
		t.Fatal("bad link accepted")
	}
	c.stop()
	again := newControlRoom(path).config()
	if again.Link != link || len(again.Inputs[0]) != 2 || again.Inputs[0][1] != 7 {
		t.Fatalf("after a restart: %+v", again)
	}
}

// Inputs become cameras through the matrix; program wins over preview.
func TestMatrix(t *testing.T) {
	c := newControlRoom(filepath.Join(t.TempDir(), "control.json"))
	c.cfg.Source, c.cfg.Inputs = "vmix", [cameras][]int{{1, 7}, {2}, {}, {2, 3}}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ok, c.inputs = true, inputTally{7: onProgram, 1: onPreview, 2: onPreview}
	c.updateLocked()
	if c.states != [cameras]byte{datalink.Program, datalink.Preview, 0, datalink.Preview} || len(c.kick) != 1 {
		t.Fatal(c.states)
	}
	<-c.kick
	c.updateLocked()
	if len(c.kick) != 0 {
		t.Fatal("nothing changed, nothing must be sent")
	}
	c.ok, c.inputs = false, nil
	c.updateLocked()
	if valid, _, _ := datalink.DecodeTally(c.sent); valid || len(c.kick) != 1 {
		t.Fatal("the studio must hear that the mixer is gone")
	}
}

// The switch of the tally: off, neither mixer nor bridge is called; settings from before the switch stay as they were.
func TestTallySwitch(t *testing.T) {
	link := "srtdata://127.0.0.1:1/?key=topsecret&fp=" + strings.Repeat("ab", 32)
	load := func(content string) ControlConfig {
		path := filepath.Join(t.TempDir(), "control.json")
		if content != "" {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return newControlRoom(path).config()
	}
	for _, k := range []struct {
		content        string
		off, remoteOff bool
	}{
		{"", true, true},
		{`{"link":"` + link + `","source":"none"}`, true, false},
		{`{"link":"` + link + `","source":"vmix","vmix_addr":"127.0.0.1"}`, false, false},
		{`{"link":"` + link + `","source":"tsl","off":true,"remote_off":true}`, true, true},
		{`{"source":"none","off":false,"remote_off":false}`, false, false},
	} {
		if c := load(k.content); c.Off != k.off || c.RemoteOff != k.remoteOff {
			t.Fatalf("%q: off %v, remote off %v", k.content, c.Off, c.RemoteOff)
		}
	}

	c := newControlRoom(filepath.Join(t.TempDir(), "control.json"))
	passed := []string{}
	c.onLink = func(l string) { passed = append(passed, l) }
	c.start()
	defer c.stop()
	hasLink := func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.link != nil }
	change := func(f func(*ControlConfig)) {
		t.Helper()
		next := c.config()
		f(&next)
		if err := c.set(next); err != nil {
			t.Fatal(err)
		}
	}
	change(func(n *ControlConfig) { n.Link = link })
	if hasLink() || len(passed) != 1 {
		t.Fatal("switched off, the tally must not connect, but talkback and cameras get the link", hasLink(), passed)
	}
	change(func(n *ControlConfig) { n.Off = false })
	if !hasLink() || len(passed) != 1 {
		t.Fatal("switched on, the tally must connect", hasLink(), passed)
	}
	change(func(n *ControlConfig) { n.Off = true })
	if hasLink() || c.config().Link != link {
		t.Fatal("switched off, the connection must end and the link stay")
	}
}
