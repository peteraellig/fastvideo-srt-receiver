package main

// Tally and remote control (boxes in General setup): takes the tally from the mixer, makes cameras of it with the tally
// matrix and sends it on two ways, each with a switch of its own: to the sender in the studio over the data channel of
// SRT Bridge (Off), and to ETH boxes and phones over the tally server (ServerOn, tallyserver.go). Works on its own: no
// receiver has to run, so it also serves when vMix, OBS or an ATEM fetches the SRT streams itself.
//
// Sending (Peter 2026-12-23): only changes. After a cut the new state goes out tallyRepeats times or until the next
// cut, then nothing. Whoever connects asks once for everything (datalink.Ask) and gets the present state.
//
// With both ways off the mixer is not called either; the talkback and the cameras have connections of their own and use
// the same link.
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

	qrcode "github.com/skip2/go-qrcode"

	"fastvideoreceiver/datalink"
	"fastvideoreceiver/wire"
)

const (
	cameras      = 4
	tallyRepeats = 20
	tallyEvery   = 50 * time.Millisecond
)

type ControlConfig struct {
	Link     string `json:"link"` // from SRT Bridge, holds the key; "" = not connected to a studio
	Off      bool   `json:"off"`  // no tally to the sender over SRT Bridge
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

	InputsActive string `json:"inputs_active"` // source "inputs": "low" = a closed contact is on, "high" = an open one

	ServerOn bool       `json:"server_on"` // tally to ETH boxes and phones over the tally server
	Boxes    []TallyBox `json:"boxes"`
	Phone    string     `json:"phone"`           // the number of this control room for phones
	Owner    string     `json:"owner,omitempty"` // secret, only for the server: we get our number back after a break
}

func defaultControl() ControlConfig {
	c := ControlConfig{Off: true, RemoteOff: true, Source: "none", VmixAddr: "127.0.0.1", TslPort: 8900, TslFirst: 1, HTTPPort: 8894,
		InputsActive: "low", Boxes: []TallyBox{}, Phone: wire.NewNumber(), Owner: wire.NewCode() + wire.NewCode()}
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
	if c.Off && !c.ServerOn {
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
	case "none", "tsl", "http", "inputs":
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
	if c.InputsActive != "high" {
		c.InputsActive = "low"
	}
	number, ok := wire.ParseNumber(c.Phone)
	if !ok || len(number) != 8 {
		number = wire.NewNumber()
	}
	if c.Phone = number; len(c.Owner) != 24 {
		c.Owner = wire.NewCode() + wire.NewCode()
	}
	boxes, err := tidyBoxes(c.Boxes)
	if err != nil {
		return err
	}
	c.Boxes = boxes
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
	server *tallyServer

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
	mute   bool // the way to the sender is being switched off: say "no tally"

	kick chan struct{} // the state changed: send it
	quit chan struct{}
}

func newControlRoom(path string) *ControlRoom {
	c := &ControlRoom{path: path, id: datalink.NewID(), events: &eventLog{}, cfg: defaultControl(), text: "no source chosen", kick: make(chan struct{}, 1), quit: make(chan struct{}), remote: newRemoteServer(), server: newTallyServer()}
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
		// One bad box must not cost the other settings.
		cfg.Boxes = slices.DeleteFunc(cfg.Boxes, func(b TallyBox) bool { _, ok := wire.ParseCode(b.Code); return !ok })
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
	c.server.set(c.config())
}

func (c *ControlRoom) stop() {
	c.apply.Lock()
	defer c.apply.Unlock()
	c.stopSource()
	c.stopLink()
	c.server.stop()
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
	cfg.Boxes = append([]TallyBox{}, cfg.Boxes...)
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
		next.TslFirst != old.TslFirst || next.InputsActive != old.InputsActive {
		c.stopSource()
		c.startSource(next)
	}
	if next.linkInUse() != old.linkInUse() {
		if next.linkInUse() == "" && c.connected() {
			c.mu.Lock()
			c.mute = true // the mixer may go on for the tally server
			c.mu.Unlock()
			c.sendTally()
			time.Sleep(3 * tallyEvery) // let it leave: the lamps go out at once
		}
		c.stopLink()
		c.mu.Lock()
		c.mute = false
		c.mu.Unlock()
		c.startLink(next)
	}
	if next.Link != old.Link && c.onLink != nil {
		c.onLink(next.Link)
	}
	c.mu.Lock()
	c.updateLocked()
	c.mu.Unlock()
	c.server.set(next)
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
			if text != c.text && !(ok && c.ok && cfg.Source == "inputs") { // which inputs are active changes with every cut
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
		if c.cfg.Source == "http" || c.cfg.Source == "inputs" {
			in = []int{i + 1} // they name the cameras themselves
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
	c.server.tally(c.ok, next)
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
	if c.link != nil && c.mute {
		c.link.Send(datalink.Tally, 0, datalink.EncodeTally(false, make([]byte, cameras)))
	} else if c.link != nil && c.sent != nil {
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
	Server   ServerState     `json:"server"`
	CanTake  bool            `json:"can_take"` // FastVideo Tally has settings on this computer
}

func (c *ControlRoom) state() ControlState {
	st := ControlState{Config: c.config()}
	if a, err := datalink.Parse(st.Config.Link); err == nil {
		st.Bridge = a.Host
	}
	st.Config.Link, st.Config.Owner = "", ""
	for i, b := range st.Config.Boxes {
		st.Config.Boxes[i].Code = wire.ShowCode(b.Code)
	}
	st.Server = c.server.state()
	_, err := os.Stat(tallyProgramFile())
	st.CanTake = err == nil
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
		now := c.config()
		in.InputsActive, in.ServerOn, in.Boxes, in.Phone = now.InputsActive, now.ServerOn, now.Boxes, now.Phone // an older page does not name them
		if !readBody(w, r, &in) {
			return
		}
		if in.Owner = now.Owner; in.KeepLink {
			in.Link = now.Link
		}
		if err := c.set(in.ControlConfig); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, c.state())
	}))
	change := func(f func(*ControlConfig) error) http.HandlerFunc {
		return sameOrigin(func(w http.ResponseWriter, r *http.Request) {
			next := c.config()
			err := f(&next)
			if err == nil {
				err = c.set(next)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, c.state())
		})
	}
	mux.HandleFunc("POST /api/control/phone", change(func(n *ControlConfig) error { n.Phone = wire.NewNumber(); return nil }))
	mux.HandleFunc("POST /api/control/take-over", change(func(n *ControlConfig) error { return n.takeOver(tallyProgramFile()) }))
	mux.HandleFunc("GET /api/control/phone.png", func(w http.ResponseWriter, r *http.Request) {
		b, err := qrcode.Encode("https://"+c.server.address()+"/"+c.config().Phone, qrcode.Medium, 400)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.HandleFunc("GET /api/control/names", func(w http.ResponseWriter, r *http.Request) {
		names := map[int]string{}
		if cfg := c.config(); cfg.sourceInUse() == "vmix" {
			if got, err := vmixNames(r.Context(), hostPort(cfg.VmixAddr, 8099)); err == nil {
				names = got
			}
		}
		writeJSON(w, names)
	})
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
