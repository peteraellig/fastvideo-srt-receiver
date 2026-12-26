package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fastvideoreceiver/talkback"
)

func TestRemoteTalk(t *testing.T) {
	e := talkback.New(talkback.Options{Path: filepath.Join(t.TempDir(), "t.json"), Write: writeConfigFile})
	s := newRemoteServer()
	s.talk = e
	get := func(url, from string, hdr ...string) (int, map[string]any) {
		r := httptest.NewRequest("GET", url, nil)
		r.RemoteAddr = from
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	const here, lan = "127.0.0.1:5000", "192.168.1.50:5000"
	if code, _ := get("/api/talk?mic=on", here); code != 409 {
		t.Error("no microphone chosen", code)
	}
	if err := e.Update(func(c *talkback.Config) {
		c.In, c.Out, c.Muted = talkback.Device{ID: "x", Name: "none such"}, talkback.Device{ID: "y", Name: "none such"}, true
	}); err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, x := range []struct {
		cmd, mic, listen string
		db               float64
	}{
		{"", "off", "on", 0}, {"?mic=on", "on", "on", 0}, {"?mic=on", "on", "on", 0}, {"?mic=toggle", "off", "on", 0},
		{"?mic=toggle", "on", "on", 0}, {"?mic=off", "off", "on", 0}, {"?listen=down", "off", "on", -2}, {"?listen=off", "off", "off", -2},
		{"?listen=up", "off", "off", 0}, {"?listen=toggle", "off", "on", 0}, {"?mic=ON&listen=up", "on", "on", 2},
	} {
		code, m := get("/api/talk"+x.cmd, here)
		if code != 200 || m["mic"] != x.mic || m["listen"] != x.listen || m["listen_db"] != x.db {
			t.Errorf("%s: %d %v", x.cmd, code, m)
		}
	}
	for range 30 {
		get("/api/talk?listen=up", here)
	}
	if _, m := get("/api/talk", here); m["listen_db"] != 20.0 {
		t.Error("upper end", m)
	}
	for _, bad := range []string{"mic=x", "mic=", "listen=x", "max=5", "mic=off&max=5", "mic=on&max=0", "mic=on&max=x", "mic=off&listen=x"} {
		if code, _ := get("/api/talk?"+bad, here); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if e.Config().Muted {
		t.Error("a wrong command changed something")
	}
	for _, x := range []struct {
		key, url, from string
		hdr            []string
		want           int
	}{
		{"", "/api/talk", lan, nil, 403}, {"", "/api/talk", "[::1]:5", nil, 200},
		{"", "/api/talk", here, []string{"Origin", "http://example.com"}, 403},
		{"", "/api/talk", here, []string{"Sec-Fetch-Site", "cross-site"}, 403}, {"", "/api/talk", here, []string{"Sec-Fetch-Site", "none"}, 200},
		{"", "/api/tally?pgm=1", here, nil, 409}, {"", "/api/state", here, nil, 404},
		{"pw", "/api/talk", here, nil, 401}, {"pw", "/api/talk?key=no", lan, nil, 401},
		{"pw", "/api/talk?key=pw", lan, nil, 200}, {"pw", "/api/talk", lan, []string{"Authorization", "Bearer pw"}, 200},
	} {
		s.key = x.key
		if code, _ := get(x.url, x.from, x.hdr...); code != x.want {
			t.Errorf("%+v: %d", x, code)
		}
	}
}

// The port follows the settings, says when it is taken, and is free again at the end.
func TestRemotePort(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := taken.Addr().(*net.TCPAddr).Port
	s := newRemoteServer()
	s.talk = talkback.New(talkback.Options{Path: filepath.Join(t.TempDir(), "t.json"), Write: writeConfigFile})
	wait := func(ok bool, part string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if o, text := s.state(); o == ok && strings.Contains(text, part) {
				return
			}
		}
		o, text := s.state()
		t.Fatalf("want %v %q, is %v %q", ok, part, o, text)
	}
	s.set(ControlConfig{HTTPPort: port})
	go s.run()
	wait(false, "could not be opened")
	taken.Close()
	wait(true, "only for this PC")
	r, err := http.Get("http://" + taken.Addr().String() + "/api/talk")
	if err != nil || r.StatusCode != 200 {
		t.Fatal(r, err)
	}
	r.Body.Close()
	s.webPort = port + 1
	s.set(ControlConfig{HTTPPort: port + 1})
	wait(false, "port of this interface")
	s.set(ControlConfig{HTTPPort: port})
	wait(true, "only for this PC")
	s.set(ControlConfig{HTTPPort: port, RemoteOff: true})
	wait(false, "switched off")
	if ln, err := net.Listen("tcp", taken.Addr().String()); err != nil {
		t.Fatal("switched off, the port stays open", err)
	} else {
		ln.Close()
	}
	s.set(ControlConfig{HTTPPort: port})
	wait(true, "only for this PC")
	s.stop()
	if ln, err := net.Listen("tcp", taken.Addr().String()); err != nil {
		t.Fatal("the port stays open", err)
	} else {
		ln.Close()
	}
}
