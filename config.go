package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// TileConfig is one sending tile: which input, which quality, where to.
type TileConfig struct {
	On         bool   `json:"on"`         // tile sends (the operator pressed Start)
	Name       string `json:"name"`       // free label shown on the tile
	Source     string `json:"source"`     // "sdi:1" .. "sdi:8" or "test"
	Codec      string `json:"codec"`      // "h264" or "hevc"
	Backend    string `json:"backend"`    // "auto", "nvidia", "intel", "software"
	Preset     string `json:"preset"`     // NVENC only: "p1" (fastest) .. "p7" (best picture); empty = p4
	Resolution int    `json:"resolution"` // output height: 0 = as the input, 1080, 720, 540, 360
	Kbps       int    `json:"kbps"`       // video bitrate
	CBR        bool   `json:"cbr"`        // constant stream: encoder CBR and the transport stream padded to a fixed rate (default)
	Keyframes  string `json:"keyframes"`  // "" or "request" = key picture only at the start and when the receiver asks (default, 0.2 s buffer); "key2" / "key1" = every 2 s / 1 s, 1 s buffer; "refresh" = intra refresh
	Sound      string `json:"sound"`      // "none", "pair1".."pair4", "mono1".."mono8" (one channel left and right), "all8", "all16"
	AudioKbps  int    `json:"akbps"`      // AAC bitrate of each stereo track
	Audio      int    `json:"audio,omitempty"` // older configurations: pair 1..4, 0 = none
	Host       string `json:"host"`       // caller: the SRT listener to call (not used as listener)
	Port       int    `json:"port"`       // caller: port of that listener; listener: the UDP port this tile waits on
	StreamID   string `json:"streamid"`
	Passphrase string `json:"passphrase"` // empty or 10..79 characters
	LatencyMs  int    `json:"latency"`
	TileKeyLen int    `json:"keylen,omitempty"` // caller with passphrase: 16, 24, 32; 0 = as in SRT setup
	linkSetup
}

// linkSetup comes from the SRT setup (one mode for all tiles); the engine copies it into every tile before it
// starts one, so a change restarts the tiles it concerns. It is not stored per tile.
type linkSetup struct {
	Mode   string `json:"-"` // "caller" or "listener"
	Bind   string `json:"-"` // listener: local address to wait on, empty = all
	KeyLen int    `json:"-"` // caller with passphrase: AES key length in bytes (16, 24, 32)
	// Listener on the shared port (mux): all tiles wait on this port, the stream ID chooses the tile; each tile
	// keeps its own latency. 0 = each tile on its own port.
	MuxPort int `json:"-"`
}

// linkHost: the address the SRT link uses, the listener to call or the local address to wait on.
func (l linkSetup) linkHost(host string) string {
	if l.Mode == "listener" {
		return l.Bind
	}
	return host
}

// ReceiverConfig is one receiving tile (caller as well); each has its own media process that decodes and plays out.
type ReceiverConfig struct {
	On         bool   `json:"on"`
	Name       string `json:"name"`
	Host       string `json:"host"` // caller: the SRT listener to call (not used as listener)
	Port       int    `json:"port"`
	StreamID   string `json:"streamid"`
	Passphrase string `json:"passphrase"`
	LatencyMs  int    `json:"latency"`
	Decoder    string `json:"decoder"` // "auto", "nvidia", "d3d11", "intel", "software"
	Output     string `json:"output"`  // "sdi:N", "omt", "ndi", "hdmi:N"
	OmtName    string `json:"omt_name"` // name of the OMT or NDI output
	Sound      string `json:"sound"`    // to the output: "all", "pair1".."pair8", "mono1".."mono16" (0.2.8)
	TileKeyLen int    `json:"keylen,omitempty"` // caller with passphrase: 16, 24, 32; 0 = as in SRT setup
	linkSetup
}

type Config struct {
	WebAddr string `json:"web_addr"`
	// SRT setup, one for all tiles: either every tile calls (for example SRT Bridge) or every tile waits for its
	// caller (the streamer calls this PC directly).
	SrtMode    string `json:"srt_mode"`    // "caller" or "listener"
	ListenPorts string `json:"listen_ports"` // listener: "mux" (default) = one port for all, the stream ID chooses the tile; "separate" = a port per tile
	ListenPort int    `json:"listen_port"` // listener: the shared port (mux), or the first port: receivers 1-4 get +0..+3, the send tile +4
	ListenIP   string `json:"listen_ip"`   // listener: local address to wait on, empty = all
	PublicIP   string `json:"public_ip"`   // listener: public IPv4 of this location, empty = asked at start
	KeyLen     int    `json:"keylen"`      // AES key length (16, 24, 32 bytes) when a tile calls with a passphrase
	// Defaults of all tiles: "Use default" in a tile's settings and "Apply defaults to all tiles" take these over.
	DefaultHost string        `json:"default_host"`
	DefaultPort int           `json:"default_port"`
	DefaultLatency int        `json:"default_latency"` // SRT latency in ms
	DefaultPass string        `json:"default_passphrase"`
	// false = written before 0.2.12, when the tiles on the shared port ran with DefaultLatency (see muxLatencies).
	MuxTileLatency bool `json:"mux_tile_latency"`
	PreviewFPS float64        `json:"preview_fps"` // preview pictures per second, 0 = off
	Production string         `json:"production"`  // name of the production last saved or loaded
	// The receiver is the counterpart of the streamer: four receiving tiles, one sending tile (the return feed).
	Receivers [4]ReceiverConfig `json:"receivers"`
	Tiles     [1]TileConfig     `json:"tiles"`
}

const sendTiles = len(Config{}.Tiles)

func defaultOmtName(i int) string { return fmt.Sprintf("FastVideo Receiver %d", i+1) }

func defaultConfig() Config {
	c := Config{WebAddr: "127.0.0.1:8891", PreviewFPS: 25, DefaultPort: 9001, DefaultLatency: 120, SrtMode: "caller", ListenPorts: "mux", ListenPort: 9001, KeyLen: 16}
	for i := range c.Tiles {
		c.Tiles[i] = TileConfig{CBR: true, AudioKbps: 192, Name: "Return to Sender", Source: "sdi:1", Codec: "h264", Backend: "auto",
			Resolution: 0, Kbps: 8000, Audio: 1, Port: 9001, StreamID: "return1", LatencyMs: 200}
	}
	for i := range c.Receivers {
		c.Receivers[i] = ReceiverConfig{Name: fmt.Sprintf("Receive %d", i+1), Port: 9001, StreamID: fmt.Sprintf("recv%d", i+1), LatencyMs: 200,
			Decoder: "auto", Output: "none", OmtName: defaultOmtName(i), Sound: "all"}
	}
	return c
}

// migrateSound fills the fields older configurations do not have.
// migrateKeyframes: "refresh10" (intra refresh + key picture every 10 s) and "second" (every second, 0.1 s buffer)
// were dropped in 0.2.3 (Peter 2026-12-04: four choices are enough); both become "key2".
func (t *TileConfig) migrateKeyframes() {
	if t.Keyframes == "refresh10" || t.Keyframes == "second" {
		t.Keyframes = "key2"
	}
}

func (t *TileConfig) migrateSound() {
	if t.Sound == "" {
		switch {
		case t.Audio >= 1 && t.Audio <= 4:
			t.Sound = fmt.Sprintf("pair%d", t.Audio)
		default:
			t.Sound = "none"
		}
	}
	t.Audio = 0
	if t.AudioKbps == 0 {
		t.AudioKbps = 192
	}
}

// soundTracks: the stereo tracks of a choice, each as left and right input channel (counted from 0).
func soundTracks(s string) ([][2]int, bool) {
	switch s {
	case "none":
		return nil, true
	case "all8", "all16":
		n := 4
		if s == "all16" {
			n = 8
		}
		l := make([][2]int, n)
		for i := range l {
			l[i] = [2]int{2 * i, 2*i + 1}
		}
		return l, true
	}
	var n int
	if _, err := fmt.Sscanf(s, "pair%d", &n); err == nil && n >= 1 && n <= 4 && s == fmt.Sprintf("pair%d", n) {
		return [][2]int{{2*n - 2, 2*n - 1}}, true
	}
	if _, err := fmt.Sscanf(s, "mono%d", &n); err == nil && n >= 1 && n <= 8 && s == fmt.Sprintf("mono%d", n) {
		return [][2]int{{n - 1, n - 1}}, true
	}
	return nil, false
}

func soundArgument(s string) string {
	tracks, _ := soundTracks(s)
	l := make([]string, len(tracks))
	for i, t := range tracks {
		l[i] = fmt.Sprintf("%d:%d", t[0], t[1])
	}
	return strings.Join(l, "/")
}

func validPreset(s string) bool { return len(s) == 2 && s[0] == 'p' && s[1] >= '1' && s[1] <= '7' }

// nvencPreset: p4 is the standard (Peter's choice); older configurations have no value.
func (t TileConfig) nvencPreset() string {
	if validPreset(t.Preset) {
		return t.Preset
	}
	return "p4"
}

var validResolutions = map[int]bool{0: true, 1080: true, 720: true, 540: true, 360: true}

func (t *TileConfig) validate() error {
	t.Name = strings.TrimSpace(t.Name)
	t.Host = strings.TrimSpace(t.Host)
	t.StreamID = strings.TrimSpace(t.StreamID)
	if len(t.Name) > 40 {
		return errors.New("the name is longer than 40 characters")
	}
	if t.Source != "test" && t.Source != "testi" && t.Source != "black" && !validSDI(t.Source) && !validOMT(t.Source) && !validNDI(t.Source) {
		return errors.New("unknown input")
	}
	if t.Codec != "h264" && t.Codec != "hevc" {
		return errors.New("codec must be H.264 or H.265")
	}
	switch t.Backend {
	case "auto", "nvidia", "intel", "software":
	default:
		return errors.New("unknown encoder")
	}
	if t.Preset == "" {
		t.Preset = "p4"
	}
	if !validPreset(t.Preset) {
		return errors.New("the NVENC preset must be p1..p7")
	}
	if !validResolutions[t.Resolution] {
		return errors.New("unknown resolution")
	}
	if t.Kbps < 300 || t.Kbps > 50000 {
		return errors.New("the bitrate must be between 300 and 50000 kbit/s")
	}
	t.migrateSound()
	t.migrateKeyframes()
	if _, ok := soundTracks(t.Sound); !ok {
		return errors.New("unknown audio choice")
	}
	if t.AudioKbps != 128 && t.AudioKbps != 192 && t.AudioKbps != 256 {
		return errors.New("the audio bitrate must be 128, 192 or 256 kbit/s per stereo track")
	}
	if !validTileKeyLen(t.TileKeyLen) {
		return errors.New("the key length must be AES-128, AES-192, AES-256 or as in SRT setup")
	}
	return checkTarget(t.Host, t.Port, t.StreamID, t.Passphrase, t.LatencyMs)
}

// missingHost: a caller needs the listener's address; a listener can bind to all addresses.
func missingHost(mode, host string) bool { return mode != "listener" && host == "" }

func (r *ReceiverConfig) validate() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Host = strings.TrimSpace(r.Host)
	r.StreamID = strings.TrimSpace(r.StreamID)
	if len(r.Name) > 40 {
		return errors.New("the name is longer than 40 characters")
	}
	switch r.Decoder {
	case "":
		r.Decoder = "auto"
	case "auto", "nvidia", "d3d11", "intel", "software":
	default:
		return errors.New("unknown decoder")
	}
	r.OmtName = strings.TrimSpace(r.OmtName)
	if r.OmtName == "" {
		r.OmtName = "FastVideo Receiver"
	}
	if len(r.OmtName) > 60 || strings.IndexFunc(r.OmtName, func(c rune) bool { return c < 32 || c > 126 || c == '(' || c == ')' }) >= 0 {
		return errors.New("the OMT/NDI name: up to 60 plain characters without brackets")
	}
	if r.Output != "none" && !validSDI(r.Output) && r.Output != "omt" && r.Output != "ndi" && !strings.HasPrefix(r.Output, "hdmi:") {
		return errors.New("unknown output")
	}
	if r.Sound == "" {
		r.Sound = "all" // older configurations
	}
	if !validRecvSound(r.Sound) {
		return errors.New("unknown audio choice")
	}
	if !validTileKeyLen(r.TileKeyLen) {
		return errors.New("the key length must be AES-128, AES-192, AES-256 or as in SRT setup")
	}
	return checkTarget(r.Host, r.Port, r.StreamID, r.Passphrase, r.LatencyMs)
}

// validTileKeyLen: 0 takes the key length of the SRT setup.
func validTileKeyLen(k int) bool { return k == 0 || k == 16 || k == 24 || k == 32 }

// validOMT: "omt:" followed by an OMT address as the discovery lists it ("HOST (name)") or as typed
// ("omt://host:port"), plain characters only. Same as in FastVideo Sender.
func validOMT(s string) bool {
	a, ok := strings.CutPrefix(s, "omt:")
	if !ok || strings.TrimSpace(a) == "" || len(a) > 200 {
		return false
	}
	return strings.IndexFunc(a, func(c rune) bool { return c < 32 || c == 127 }) < 0
}

// validNDI: "ndi:" followed by an NDI source name as the search lists it ("HOST (name)"), plain characters only.
func validNDI(s string) bool {
	a, ok := strings.CutPrefix(s, "ndi:")
	if !ok || strings.TrimSpace(a) == "" || len(a) > 200 {
		return false
	}
	return strings.IndexFunc(a, func(c rune) bool { return c < 32 || c == 127 }) < 0
}

// validRecvSound: sound a receiving tile passes to its output (0.2.8): "all", "pair1".."pair8" (stereo group),
// "mono1".."mono16" (that channel left and right).
func validRecvSound(s string) bool {
	if s == "all" {
		return true
	}
	var n int
	if _, err := fmt.Sscanf(s, "pair%d", &n); err == nil && n >= 1 && n <= 8 && s == fmt.Sprintf("pair%d", n) {
		return true
	}
	if _, err := fmt.Sscanf(s, "mono%d", &n); err == nil && n >= 1 && n <= 16 && s == fmt.Sprintf("mono%d", n) {
		return true
	}
	return false
}

func validSDI(s string) bool {
	var n int
	_, err := fmt.Sscanf(s, "sdi:%d", &n)
	return err == nil && n >= 1 && n <= 8 && s == fmt.Sprintf("sdi:%d", n)
}

// checkDefaults: the default listener address may be empty (not set yet).
func checkDefaults(host string, port, latency int) error {
	if host != "" && (strings.ContainsAny(host, " /\\") || len(host) > 253) {
		return errors.New("the default listener IP is not a valid address")
	}
	if port < 1 || port > 65535 {
		return errors.New("the default port must be 1..65535")
	}
	if latency < 20 || latency > 8000 {
		return errors.New("the default latency must be 20..8000 ms")
	}
	return nil
}

// checkTarget: an empty host is allowed while the tile is not used; Start refuses it.
func checkTarget(host string, port int, streamID, pass string, latency int) error {
	if host != "" && (strings.ContainsAny(host, " /\\") || len(host) > 253) {
		return errors.New("the host is not a valid address")
	}
	if port < 1 || port > 65535 {
		return errors.New("the port must be 1..65535")
	}
	if len(streamID) > 512 {
		return errors.New("the stream ID is too long")
	}
	if pass != "" && (len(pass) < 10 || len(pass) > 79) {
		return errors.New("the passphrase must have 10..79 characters (or stay empty)")
	}
	if latency < 20 || latency > 8000 {
		return errors.New("the SRT latency must be 20..8000 ms")
	}
	return nil
}

// normalizeSrt fills what older files do not have.
func (c *Config) normalizeSrt() {
	if c.SrtMode != "listener" {
		c.SrtMode = "caller"
	}
	if c.ListenPorts != "separate" {
		c.ListenPorts = "mux"
	}
	if c.ListenPort < 1 || c.ListenPort > 65535-4 {
		c.ListenPort = 9001
	}
	if c.KeyLen != 24 && c.KeyLen != 32 {
		c.KeyLen = 16
	}
}

// muxed: every tile waits on the one shared port.
func (c Config) muxed() bool { return c.SrtMode == "listener" && c.ListenPorts == "mux" }

// muxLatencies: before 0.2.12 all tiles on the shared port ran with the latency of SRT setup, whatever the tile
// said. Settings from then keep what was really in use: the tiles take that value over once.
func muxLatencies(latency int, receivers []ReceiverConfig, tiles []TileConfig) {
	for i := range receivers {
		receivers[i].LatencyMs = latency
	}
	for i := range tiles {
		tiles[i].LatencyMs = latency
	}
}

// muxIDProblem: on the shared port the stream ID tells the tiles apart, so each needs its own (not empty).
func muxIDProblem(c Config) error {
	seen := map[string]string{}
	check := func(who, id string) error {
		if id == "" {
			return fmt.Errorf("one port for all (mux): %s needs a stream ID", who)
		}
		if o, ok := seen[id]; ok {
			return fmt.Errorf("one port for all (mux): %s and %s have the same stream ID %q", o, who, id)
		}
		seen[id] = who
		return nil
	}
	for i, r := range c.Receivers {
		if err := check(fmt.Sprintf("receiver %d", i+1), strings.TrimSpace(r.StreamID)); err != nil {
			return err
		}
	}
	for _, t := range c.Tiles {
		if err := check("Return to Sender", strings.TrimSpace(t.StreamID)); err != nil {
			return err
		}
	}
	return nil
}

func targetAddr(host string, port int) string { return net.JoinHostPort(host, fmt.Sprint(port)) }

// ---- file ----

var cfgMu sync.Mutex

// firstConfig: the settings of a new installation.
func firstConfig() Config {
	c := defaultConfig()
	for i := range c.Tiles {
		c.Tiles[i].migrateSound()
		c.Tiles[i].migrateKeyframes()
	}
	c.MuxTileLatency = true
	return c
}

// parseConfig reads the settings file, also one of an older version (loadConfig: safefile.go).
func parseConfig(path string, b []byte) (Config, error) {
	c := defaultConfig()
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}) // a BOM from Notepad
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	// "sound" is empty in the defaults, so an older file keeps its audio pair.
	var raw struct {
		Tiles     []map[string]any `json:"tiles"`
		Receivers []map[string]any `json:"receivers"`
		SrtMode     *string          `json:"srt_mode"`
		ListenPorts *string          `json:"listen_ports"`
	}
	json.Unmarshal(b, &raw)
	// 0.1.2 had the mode in each tile: one listening tile makes the whole receiver a listener.
	if raw.SrtMode == nil {
		for _, m := range append(raw.Tiles, raw.Receivers...) {
			if m["mode"] == "listener" {
				c.SrtMode = "listener"
			}
		}
	}
	// 0.1.2 and 0.1.3 listened with a port per tile; they keep it (mux needs a stream ID in every tile).
	if raw.ListenPorts == nil && c.SrtMode == "listener" {
		c.ListenPorts = "separate"
	}
	c.normalizeSrt()
	for i := range c.Tiles {
		if i < len(raw.Tiles) {
			if _, ok := raw.Tiles[i]["audio"]; !ok && raw.Tiles[i]["sound"] == nil {
				c.Tiles[i].Audio = 1
			}
		}
		c.Tiles[i].migrateSound()
		c.Tiles[i].migrateKeyframes()
	}
	if !c.MuxTileLatency {
		if c.muxed() && c.DefaultLatency >= 20 {
			muxLatencies(c.DefaultLatency, c.Receivers[:], c.Tiles[:])
		}
		c.MuxTileLatency = true
	}
	return c, nil
}

// saveConfig writes atomically: a half written file never replaces a good one (safefile.go).
func saveConfig(path string, c Config) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	return writeConfigFile(path, b)
}
