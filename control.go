package main

// Tally and remote control (boxes in General setup): takes the tally from the mixer, makes cameras of it with the tally
// matrix and sends it to the studio over the data channel of SRT Bridge. Works on its own: no receiver has to run, so it also
// serves when vMix, OBS or an ATEM fetches the SRT streams itself.
//
// Sending (Peter 2026-12-23): only changes. After a cut the new state goes out tallyRepeats times or until the next
// cut, then nothing. Whoever connects asks once for everything (datalink.Ask) and gets the present state.
//
// Switched off (Off), neither the mixer nor the bridge is called; the talkback and the cameras have connections of
// their own and use the same link.
//
// The settings are in control.json next to config.json, not in the productions: they hold the key of the bridge.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"fastvideoreceiver/datalink"
)

const (
	cameras      = 4
	tallyRepeats = 20
	tallyEvery   = 50 * time.Millisecond
)

type ControlConfig struct {
	Link     string `json:"link"` // from SRT Bridge, holds the key; "" = not connected to a studio
	Off      bool   `json:"off"`  // the tally is switched off in General setup
	Source   string `json:"source"`
	VmixAddr string `json:"vmix_addr"`
	AtemAddr string `json:"atem_addr"`
	TslPort  int    `json:"tsl_port"`
	TslFirst int    `json:"tsl_first"` // TSL display number of input 1
	HTTPPort int    `json:"http_port"` // remote control (remote.go)
	HTTPKey  string `json:"http_key"`  // its password; "" = see remote.go who may send
	// RemoteOff: the port of the remote control is closed.
	RemoteOff bool            `json:"remote_off"`
	Names     [cameras]string `json:"names"`
	Inputs    [cameras][]int  `json:"inputs"` // mixer inputs that show this camera
}

func defaultControl() ControlConfig {
	c := ControlConfig{Off: true, RemoteOff: true, Source: "none", VmixAddr: "127.0.0.1", TslPort: 8900, TslFirst: 1, HTTPPort: 8894}
	for i := range c.Inputs {
		c.Names[i], c.Inputs[i] = "Camera "+string(rune('1'+i)), []int{i + 1}
	}
	return c
}

// linkInUse and sourceInUse are what the tally itself works with.
func (c *ControlConfig) linkInUse() string {
	if c.Off {
		return ""
	}
	return c.Link
}

func (c *ControlConfig) sourceInUse() string {
	if c.Off {
		return "none"
	}
	return c.Source
}

func (c *ControlConfig) validate() error {
	c.Link, c.VmixAddr, c.AtemAddr, c.HTTPKey = strings.TrimSpace(c.Link), strings.TrimSpace(c.VmixAddr), strings.TrimSpace(c.AtemAddr), strings.TrimSpace(c.HTTPKey)
	if c.Link != "" {
		if _, err := datalink.Parse(c.Link); err != nil {
			return err
		}
	}
	switch c.Source {
	case "none", "tsl", "http":
	case "vmix":
		if c.VmixAddr == "" {
			return errors.New("the address of the vMix PC is missing")
		}
	case "atem":
		if c.AtemAddr == "" {
			return errors.New("the address of the ATEM is missing")
		}
	default:
		return errors.New("unknown tally source")
	}
	for _, p := range []int{c.TslPort, c.HTTPPort} {
		if p < 1 || p > 65535 {
			return errors.New("ports are 1 to 65535")
		}
	}
	if c.TslFirst < 0 || c.TslFirst > 65000 {
		return errors.New("the first TSL display is 0 to 65000")
	}
	for i := range c.Inputs {
		if c.Names[i] = strings.TrimSpace(c.Names[i]); len([]rune(c.Names[i])) > 40 {
			return errors.New("a camera name has at most 40 characters")
		}
		if len(c.Inputs[i]) > 50 {
			return errors.New("too many inputs for one camera")
		}
		for _, n := range c.Inputs[i] {
			if n < 1 || n > maxInput {
				return errors.New("inputs are 1 to 1000")
			}
		}
		slices.Sort(c.Inputs[i])
		c.Inputs[i] = append([]int{}, slices.Compact(c.Inputs[i])...)
	}
	return nil
}

type ControlRoom struct {
	path   string
	id     string
	events *eventLog // for "Show data"
	// The talkback uses the same link; set before the interface starts.
	onLink func(string)
	remote *remoteServer

	apply sync.Mutex // one change of the settings at a time
	stopC context.CancelFunc
	doneC chan struct{}

	mu     sync.Mutex
	cfg    ControlConfig
	ok     bool // the mixer is there
	text   string
	inputs inputTally
	states [cameras]byte
	sent   []byte // the present state as it goes out
	link   *datalink.Link

	kick chan struct{} // the state changed: send it
	quit chan struct{}
}

func newControlRoom(path string) *ControlRoom {
	c := &ControlRoom{path: path, id: datalink.NewID(), events: &eventLog{}, cfg: defaultControl(), text: "no source chosen", kick: make(chan struct{}, 1), quit: make(chan struct{}), remote: newRemoteServer()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c
	}
	cfg := defaultControl()
	if err == nil {
		b := bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
		var has struct {
			Off       *bool `json:"off"`
			RemoteOff *bool `json:"remote_off"`
		}
		if err = json.Unmarshal(b, &cfg); err == nil && json.Unmarshal(b, &has) == nil {
			if has.Off == nil {
				cfg.Off = cfg.Source == "none" // stored before there was a switch: on when it was set up
			}
			if has.RemoteOff == nil {
				cfg.RemoteOff = false // the port was always open
			}
		}
	}
	if err == nil {
		err = cfg.validate()
	}
	if err != nil {
		log.Printf("control room: %s could not be used, starting with the standard: %v", path, err)
		os.WriteFile(path+".damaged", b, 0o600)
		return c
	}
	c.cfg = cfg
	return c
}

func (c *ControlRoom) start() {
	go c.sendLoop()
	c.apply.Lock()
	defer c.apply.Unlock()
	c.remote.set(c.config())
	go c.remote.run()
	c.startSource(c.config())
	c.startLink(c.config())
}

func (c *ControlRoom) stop() {
	c.apply.Lock()
	defer c.apply.Unlock()
	c.stopSource()
	c.stopLink()
	c.remote.stop()
	close(c.quit)
}

func (c *ControlRoom) config() ControlConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg := c.cfg
	for i := range cfg.Inputs {
		cfg.Inputs[i] = append([]int{}, cfg.Inputs[i]...)
	}
	return cfg
}

// set saves new settings and restarts only what they concern.
func (c *ControlRoom) set(next ControlConfig) error {
	if err := next.validate(); err != nil {
		return err
	}
	c.apply.Lock()
	defer c.apply.Unlock()
	old := c.config()
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeConfigFile(c.path, b); err != nil {
		return errors.New("could not save the settings: " + err.Error())
	}
	c.mu.Lock()
	c.cfg = next
	c.mu.Unlock()
	c.remote.set(next)
	if next.sourceInUse() != old.sourceInUse() || next.VmixAddr != old.VmixAddr || next.AtemAddr != old.AtemAddr || next.TslPort != old.TslPort ||
		next.TslFirst != old.TslFirst {
		c.stopSource()
		c.startSource(next)
	}
	if next.linkInUse() != old.linkInUse() {
		if next.linkInUse() == "" && c.connected() {
			time.Sleep(3 * tallyEvery) // stopSource has said "no tally", let it leave: the lamps go out at once
		}
		c.stopLink()
		c.startLink(next)
	}
	if next.Link != old.Link && c.onLink != nil {
		c.onLink(next.Link)
	}
	c.mu.Lock()
	c.updateLocked()
	c.mu.Unlock()
	return nil
}

func (c *ControlRoom) connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.link != nil && c.link.Status().Connected
}

func (c *ControlRoom) startSource(cfg ControlConfig) {
	cfg.Source = cfg.sourceInUse()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.stopC, c.doneC = cancel, done
	go func() {
		defer close(done)
		runSource(ctx, cfg, c.remote, func(ok bool, text string, in inputTally) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if ctx.Err() != nil {
				return // already replaced by another source
			}
			if text != c.text {
				log.Printf("control room: %s", text)
			}
			c.ok, c.text, c.inputs = ok, text, in
			c.updateLocked()
		})
	}()
}

func (c *ControlRoom) stopSource() {
	if c.stopC == nil {
		return
	}
	c.stopC()
	<-c.doneC
	c.stopC = nil
	c.mu.Lock()
	c.ok, c.text, c.inputs = false, "starting", nil
	c.updateLocked()
	c.mu.Unlock()
}

// updateLocked makes camera states of the inputs; a change is sent. Call with c.mu held.
func (c *ControlRoom) updateLocked() {
	var next [cameras]byte
	for i := range next {
		in := c.cfg.Inputs[i]
		if c.cfg.Source == "http" {
			in = []int{i + 1} // the commands name cameras
		}
		var v byte
		for _, n := range in {
			v |= c.inputs[n]
		}
		switch {
		case v&onProgram != 0:
			next[i] = datalink.Program
		case v&onPreview != 0:
			next[i] = datalink.Preview
		}
	}
	msg := datalink.EncodeTally(c.ok, next[:])
	if bytes.Equal(msg, c.sent) {
		return
	}
	c.states, c.sent = next, msg
	if c.link != nil {
		c.events.add(tallyText(c.ok, next[:]))
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// sendLoop repeats a change tallyRepeats times; the next change starts over with the new state.
func (c *ControlRoom) sendLoop() {
	t := time.NewTicker(tallyEvery)
	defer t.Stop()
	left := 0
	for {
		var tick <-chan time.Time
		if left > 0 {
			tick = t.C
		}
		select {
		case <-c.quit:
			return
		case <-c.kick:
			left = tallyRepeats
		case <-tick:
		}
		c.sendTally()
		left--
	}
}

func (c *ControlRoom) sendTally() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != nil && c.sent != nil {
		c.link.Send(datalink.Tally, 0, c.sent)
	}
}

func (c *ControlRoom) startLink(cfg ControlConfig) {
	a, err := datalink.Parse(cfg.linkInUse())
	if err != nil {
		return // no link or switched off; validate has checked the others
	}
	name, _ := os.Hostname()
	var lastErr string // only used on the goroutine of the link
	c.mu.Lock()
	defer c.mu.Unlock()
	c.link = datalink.Start(a, datalink.Options{
		Role: "control", Channel: "ctl", ID: c.id, Name: name,
		OnConnect: func() {
			lastErr = ""
			log.Printf("control room: connected to SRT Bridge %s", a.Host)
			c.events.add("Connection for tally made")
			c.sendTally() // the studios may have missed changes
		},
		OnLost: func(err error) {
			if err.Error() != lastErr {
				lastErr = err.Error()
				log.Printf("control room: no connection to SRT Bridge %s: %v", a.Host, err)
				c.events.add("No connection for tally: " + err.Error())
			}
		},
		OnFrame: func(f datalink.Frame) {
			if f.Type == datalink.Ask {
				c.events.add("The studio asks for the present tally")
				c.sendTally()
			}
		},
	})
}

func (c *ControlRoom) stopLink() {
	c.mu.Lock()
	l := c.link
	c.link = nil
	c.mu.Unlock()
	if l != nil {
		l.Close() // without c.mu: its callbacks take it
	}
}

// ControlState is what the tab shows. The key in the link stays here.
type ControlState struct {
	Config   ControlConfig   `json:"config"`
	Bridge   string          `json:"bridge"` // host:port of the link, "" = no link
	Link     datalink.Status `json:"link"`
	SourceOK bool            `json:"source_ok"`
	Source   string          `json:"source_text"`
	Inputs   inputTally      `json:"inputs"`
	States   [cameras]byte   `json:"states"`
	RemoteOK bool            `json:"remote_ok"`
	Remote   string          `json:"remote_text"`
}

func (c *ControlRoom) state() ControlState {
	st := ControlState{Config: c.config()}
	if a, err := datalink.Parse(st.Config.Link); err == nil {
		st.Bridge = a.Host
	}
	st.Config.Link = ""
	st.RemoteOK, st.Remote = c.remote.state()
	c.mu.Lock()
	defer c.mu.Unlock()
	st.SourceOK, st.Source, st.States, st.Inputs = c.ok, c.text, c.states, inputTally{}
	for n, v := range c.inputs {
		st.Inputs[n] = v
	}
	if c.link != nil {
		st.Link = c.link.Status()
	}
	return st
}

func (c *ControlRoom) handlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/control/addresses", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, lanAddresses()) })
	mux.HandleFunc("GET /api/control", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, c.state()) })
	mux.HandleFunc("PUT /api/control", sameOrigin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ControlConfig
			KeepLink bool `json:"keep_link"` // the page does not know the link
		}
		if !readBody(w, r, &in) {
			return
		}
		if in.KeepLink {
			in.Link = c.config().Link
		}
		if err := c.set(in.ControlConfig); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, c.state())
	}))
}

// lanAddresses: IPv4 addresses of this PC for other devices, for the help.
func lanAddresses() []string {
	out := []string{}
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	return out
}
