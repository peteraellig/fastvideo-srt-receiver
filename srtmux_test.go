package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// libsrt's threads are ended before the test program exits, as the program itself does it.
func TestMain(m *testing.M) {
	code := m.Run()
	srtCleanup()
	os.Exit(code)
}

// Two tiles on the shared port with different latencies: a caller that asks for less gets the latency of the tile
// its stream ID names (a real SRT handshake on this PC, needs third_party\srt\bin\srt.dll).
func TestMuxLatencyPerTile(t *testing.T) {
	if srtInit() != nil {
		t.Skip("srt.dll not built")
	}
	const port = 39217
	quit := make(chan struct{})
	defer close(quit)
	for id, want := range map[string]int{"fast": 30, "slow": 200} {
		l := newSrtLink(id, linkSetup{Mode: "listener", Bind: "127.0.0.1", MuxPort: port}, "", 1, id, "", want)
		defer l.close()
		if err := l.ensureListener(); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]int{"fast": 30, "slow": 200} {
		c, err := srtDial("127.0.0.1", port, srtOptions{LatencyMs: 20, StreamID: id}, quit)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		defer c.Close()
		time.Sleep(100 * time.Millisecond)
		st, ok := c.Stats()
		if !ok || st.sndTsbPdMs != want || st.rcvTsbPdMs != want {
			t.Errorf("%s: latency in use %d/%d ms, want %d", id, st.sndTsbPdMs, st.rcvTsbPdMs, want)
		}
	}
}

// A file from before 0.2.12: on the shared port the tiles ran with the latency of SRT setup, so they take that over
// once; with a port per tile, or once marked, the tiles keep their own.
func TestMuxLatencyMigration(t *testing.T) {
	for _, c := range []struct {
		file string
		want int
	}{
		{`{"srt_mode":"listener","listen_ports":"mux","default_latency":120,"receivers":[{"latency":40}]}`, 120},
		{`{"srt_mode":"listener","listen_ports":"separate","default_latency":120,"receivers":[{"latency":40}]}`, 40},
		{`{"srt_mode":"listener","listen_ports":"mux","default_latency":120,"mux_tile_latency":true,"receivers":[{"latency":40}]}`, 40},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		got, _, err := loadConfig(path)
		if err != nil || got.Receivers[0].LatencyMs != c.want || !got.MuxTileLatency {
			t.Errorf("%s: latency %d (%v), want %d", c.file, got.Receivers[0].LatencyMs, err, c.want)
		}
	}
}
