package main

// Productions: named copies of the whole setup (the four receivers and the send tile with their SRT targets, and the
// preview rate), one JSON file each in the folder "productions" next to config.json. The files can be copied to
// another PC. The current settings are stored in config.json all the time, with or without a production.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

type Production struct {
	Saved string `json:"saved"`
	// Port 0 = a production stored before there were defaults; loading it keeps the present ones.
	DefaultHost string         `json:"default_host"`
	DefaultPort int            `json:"default_port"`
	// 0 as well: stored without a default latency.
	DefaultLatency int `json:"default_latency"`
	// as in Config: false = saved before 0.2.12
	MuxTileLatency bool `json:"mux_tile_latency"`
	// Empty / 0: stored before the SRT setup had them; loading keeps the present ones. The public and local address
	// belong to the location, not to the production.
	SrtMode     string `json:"srt_mode"`
	ListenPort  int    `json:"listen_port"`
	ListenPorts string `json:"listen_ports"`
	KeyLen      int    `json:"keylen"`
	DefaultPass string `json:"default_passphrase"`
	PreviewFPS float64        `json:"preview_fps"`
	Receivers  [4]ReceiverConfig `json:"receivers"`
	Tiles      [sendTiles]TileConfig `json:"tiles"`
}

// ProductionState is what the interface shows.
type ProductionState struct {
	List    []string `json:"list"`
	Current string   `json:"current"` // the production last saved or loaded
	Changed bool     `json:"changed"` // the settings differ from that file
	Folder  string   `json:"folder"`
}

func (e *Engine) productionDir() string { return filepath.Join(filepath.Dir(e.cfgPath), "productions") }

// productionName checks a name that becomes a file name.
func productionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("enter a name for the production")
	}
	if len([]rune(name)) > 60 {
		return "", errors.New("the name is longer than 60 characters")
	}
	if strings.ContainsAny(name, `\/:*?"<>|`) || strings.IndexFunc(name, func(c rune) bool { return c < 32 }) >= 0 {
		return "", errors.New(`the name must not contain \ / : * ? " < > |`)
	}
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return "", errors.New("the name must not start or end with a dot")
	}
	base := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	reserved := base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" ||
		(len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9')
	if reserved {
		return "", errors.New("Windows does not allow this name")
	}
	return name, nil
}

// settingsOf is the part of the configuration a production holds. Whether something is running is not part of it.
func settingsOf(c Config) Production {
	p := Production{DefaultHost: c.DefaultHost, DefaultPort: c.DefaultPort, DefaultLatency: c.DefaultLatency, PreviewFPS: c.PreviewFPS, Tiles: c.Tiles, Receivers: c.Receivers,
		MuxTileLatency: c.MuxTileLatency, SrtMode: c.SrtMode, ListenPort: c.ListenPort, ListenPorts: c.ListenPorts, KeyLen: c.KeyLen, DefaultPass: c.DefaultPass}
	for i := range p.Tiles {
		p.Tiles[i].On, p.Tiles[i].linkSetup = false, linkSetup{}
	}
	for i := range p.Receivers {
		p.Receivers[i].On, p.Receivers[i].linkSetup = false, linkSetup{}
	}
	return p
}

func readProduction(path string) (Production, error) {
	d := defaultConfig()
	p := Production{PreviewFPS: d.PreviewFPS, Tiles: d.Tiles, Receivers: d.Receivers}
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if len(b) > 1<<20 {
		return p, errors.New("the file is too large for a production")
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &p); err != nil {
		return p, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	for i := range p.Tiles {
		p.Tiles[i].On = false
		if err := p.Tiles[i].validate(); err != nil {
			return p, fmt.Errorf("send tile: %w", err)
		}
	}
	for i := range p.Receivers {
		p.Receivers[i].On = false
		if err := p.Receivers[i].validate(); err != nil {
			return p, fmt.Errorf("receiver %d: %w", i+1, err)
		}
	}
	// What the file does not have is checked with a valid stand-in and stays 0.
	port, latency := p.DefaultPort, p.DefaultLatency
	if port == 0 {
		port = d.DefaultPort
	}
	if latency == 0 {
		latency = d.DefaultLatency
	}
	if err := checkDefaults(p.DefaultHost, port, latency); err != nil {
		return p, err
	}
	if p.SrtMode != "" && p.SrtMode != "caller" && p.SrtMode != "listener" {
		return p, errors.New("unknown SRT mode")
	}
	if p.ListenPorts != "" && p.ListenPorts != "mux" && p.ListenPorts != "separate" {
		return p, errors.New("unknown listener ports choice")
	}
	if p.SrtMode == "listener" && p.ListenPorts == "mux" { // shared port: the stream IDs tell the tiles apart
		if err := muxIDProblem(Config{Receivers: p.Receivers, Tiles: p.Tiles}); err != nil {
			return p, err
		}
	} else if p.SrtMode == "listener" && p.ListenPorts == "separate" { // each listening tile needs its own port
		seen := map[int]bool{}
		for _, port := range []int{p.Receivers[0].Port, p.Receivers[1].Port, p.Receivers[2].Port, p.Receivers[3].Port, p.Tiles[0].Port} {
			if seen[port] {
				return p, fmt.Errorf("two tiles listen on port %d", port)
			}
			seen[port] = true
		}
	}
	if p.ListenPort != 0 && (p.ListenPort < 1 || p.ListenPort > 65535-4) {
		return p, errors.New("the first listener port must be 1..65531")
	}
	if p.KeyLen != 0 && p.KeyLen != 16 && p.KeyLen != 24 && p.KeyLen != 32 {
		return p, errors.New("unknown key length")
	}
	if p.DefaultPass != "" && (len(p.DefaultPass) < 10 || len(p.DefaultPass) > 79) {
		return p, errors.New("the default passphrase must have 10..79 characters")
	}
	if _, ok := previewGaps[p.PreviewFPS]; !ok {
		p.PreviewFPS = d.PreviewFPS
	}
	if !p.MuxTileLatency {
		if p.SrtMode == "listener" && p.ListenPorts == "mux" && p.DefaultLatency >= 20 {
			muxLatencies(p.DefaultLatency, p.Receivers[:], p.Tiles[:])
		}
		p.MuxTileLatency = true
	}
	return p, nil
}

// rememberProductionLocked keeps the stored form of the current production, to tell whether something changed.
func (e *Engine) rememberProductionLocked() {
	e.prodStored = nil
	if e.cfg.Production == "" {
		return
	}
	if p, err := readProduction(filepath.Join(e.productionDir(), e.cfg.Production+".json")); err == nil {
		p.Saved = ""
		e.prodStored = &p
	}
}

func (e *Engine) productionStateLocked() ProductionState {
	st := ProductionState{List: []string{}, Current: e.cfg.Production, Folder: e.productionDir()}
	files, _ := os.ReadDir(e.productionDir())
	for _, f := range files {
		if n := f.Name(); !f.IsDir() && strings.EqualFold(filepath.Ext(n), ".json") {
			st.List = append(st.List, n[:len(n)-5])
		}
	}
	sort.Slice(st.List, func(a, b int) bool { return strings.ToLower(st.List[a]) < strings.ToLower(st.List[b]) })
	if st.Current != "" {
		st.Changed = true
		if e.prodStored != nil {
			now, stored := settingsOf(e.cfg), *e.prodStored
			if stored.DefaultPort == 0 {
				stored.DefaultHost, stored.DefaultPort = now.DefaultHost, now.DefaultPort
			}
			if stored.DefaultLatency == 0 {
				stored.DefaultLatency = now.DefaultLatency
			}
			if stored.SrtMode == "" {
				stored.SrtMode, stored.DefaultPass = now.SrtMode, now.DefaultPass
			}
			if stored.ListenPort == 0 {
				stored.ListenPort = now.ListenPort
			}
			if stored.ListenPorts == "" {
				stored.ListenPorts = now.ListenPorts
			}
			if stored.KeyLen == 0 {
				stored.KeyLen = now.KeyLen
			}
			st.Changed = !reflect.DeepEqual(now, stored)
		}
	}
	return st
}

func (e *Engine) saveProduction(name string) error {
	name, err := productionName(name)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	p := settingsOf(e.cfg)
	p.Saved = time.Now().Format("2006-01-02 15:04:05")
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.productionDir(), 0o700); err != nil {
		return err
	}
	path := filepath.Join(e.productionDir(), name+".json")
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	e.cfg.Production = name
	e.rememberProductionLocked()
	return saveConfig(e.cfgPath, e.cfg)
}

// loadProduction takes over a stored setup. Everything stops: nothing goes on air before somebody presses Start.
func (e *Engine) loadProduction(name string) error {
	name, err := productionName(name)
	if err != nil {
		return err
	}
	p, err := readProduction(filepath.Join(e.productionDir(), name+".json"))
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Tiles, e.cfg.Receivers, e.cfg.PreviewFPS, e.cfg.Production = p.Tiles, p.Receivers, p.PreviewFPS, name
	if p.DefaultPort != 0 {
		e.cfg.DefaultHost, e.cfg.DefaultPort = p.DefaultHost, p.DefaultPort
	}
	if p.DefaultLatency != 0 {
		e.cfg.DefaultLatency = p.DefaultLatency
	}
	if p.SrtMode != "" {
		e.cfg.SrtMode, e.cfg.DefaultPass = p.SrtMode, p.DefaultPass
	}
	if p.ListenPort != 0 {
		e.cfg.ListenPort = p.ListenPort
	}
	if p.ListenPorts != "" {
		e.cfg.ListenPorts = p.ListenPorts
	}
	if p.KeyLen != 0 {
		e.cfg.KeyLen = p.KeyLen
	}
	if e.cfg.SrtMode == "listener" && e.cfg.PublicIP == "" && e.publicIP == "" {
		go e.findPublicIP()
	}
	setPreviewRate(p.PreviewFPS)
	e.applyLocked()
	e.rememberProductionLocked()
	return saveConfig(e.cfgPath, e.cfg)
}

func (e *Engine) deleteProduction(name string) error {
	name, err := productionName(name)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := os.Remove(filepath.Join(e.productionDir(), name+".json")); err != nil {
		return err
	}
	if strings.EqualFold(e.cfg.Production, name) {
		e.cfg.Production = ""
		e.rememberProductionLocked()
	}
	return saveConfig(e.cfgPath, e.cfg)
}
