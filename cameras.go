package main

// Camera control: the network of the cameras in the studio, brought here over the data channel of SRT Bridge (package
// camnet). Every camera gets an address of its own on this PC, either on a network adapter, where a mixer or a control
// desk reaches it as if the camera stood here, or one that only exists on this PC (127.0.0.x) when vMix runs here too.
// It uses the link of the control room and a connection of its own ("lan"), which only exists while it is active.
//
// The settings are in cameras.json next to config.json, not in the productions: the addresses belong to this PC.

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"fastvideoreceiver/camnet"
	"fastvideoreceiver/datalink"
)

type RoomCamera struct {
	Addr  string `json:"addr"`  // on this PC, "" = none
	Added bool   `json:"added"` // this program has put it on the adapter and may take it away again
}

type camerasConfig struct {
	On   bool                       `json:"on"`
	Cams [camnet.Cameras]RoomCamera `json:"cameras"`
	Rule bool                       `json:"rule"` // this program has made a firewall rule for the addresses
}

func (c *camerasConfig) validate() error {
	for i := range c.Cams {
		if a := c.Cams[i].Addr; a != "" {
			if ip, err := netip.ParseAddr(a); err != nil || !ip.Is4() || !(ip.IsPrivate() || ip.IsLoopback()) || a == "127.0.0.1" {
				return errors.New("this address cannot be used for a camera")
			}
			for _, o := range c.Cams[:i] {
				if o.Addr == a {
					return errors.New("another camera has this address")
				}
			}
		}
	}
	return nil
}

type cameraRoom struct {
	path   string
	id     string
	net    *camnet.Control
	events *eventLog // for "Show data", shared with the tally

	apply sync.Mutex // one change at a time

	mu     sync.Mutex
	cfg    camerasConfig
	wanted string // link from SRT Bridge
	used   string // the one the connection was made with
	link   *datalink.Link
}

func newCameraRoom(path, wanted string, events *eventLog) *cameraRoom {
	c := &cameraRoom{path: path, id: datalink.NewID(), wanted: wanted, events: events}
	b, err := os.ReadFile(path)
	if err == nil {
		var cfg camerasConfig
		if err = json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &cfg); err == nil {
			err = cfg.validate()
		}
		if err == nil {
			c.cfg = cfg
		} else {
			log.Printf("camera control: %s could not be used, starting without: %v", path, err)
			os.WriteFile(path+".damaged", b, 0o600)
		}
	}
	c.net = camnet.NewControl(camnet.Options{
		Send: func(typ, cam byte, b []byte) bool {
			l := c.current()
			return l != nil && l.Send(typ, cam, b)
		},
		Event: func(s string) { log.Printf("camera control: %s", s) },
	})
	return c
}

func (c *cameraRoom) current() *datalink.Link {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.link
}

func (c *cameraRoom) config() camerasConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func (c *cameraRoom) start() { c.apply.Lock(); defer c.apply.Unlock(); c.connect() }

// stop: the studio stops driven cameras by itself when nothing comes any more.
func (c *cameraRoom) stop() {
	c.setLink("")
	c.net.Close()
}

func (c *cameraRoom) setLink(link string) {
	c.apply.Lock()
	defer c.apply.Unlock()
	c.mu.Lock()
	c.wanted = link
	c.mu.Unlock()
	c.connect()
}

// connect makes ports and connection fit the settings; call with apply held.
func (c *cameraRoom) connect() {
	cfg := c.config()
	var addr [camnet.Cameras]string
	any := false
	if cfg.On {
		for i, k := range cfg.Cams {
			addr[i] = k.Addr
			any = any || k.Addr != ""
		}
	}
	c.net.Set(addr)
	c.mu.Lock()
	want, old := c.wanted, c.link
	if !any {
		want = ""
	}
	if want == c.used {
		c.mu.Unlock()
		return
	}
	c.link, c.used = nil, want
	c.mu.Unlock()
	if old != nil {
		old.Close() // without c.mu: its callbacks take it
	}
	c.net.Lost()
	a, err := datalink.Parse(want)
	if err != nil {
		return // no link, no camera or switched off
	}
	name, _ := os.Hostname()
	var lastErr string // only used on the goroutine of the link
	l := datalink.Start(a, datalink.Options{
		Role: "control", Channel: "lan", ID: c.id, Name: name,
		OnFrame: func(f datalink.Frame) { c.net.Receive(f.Type, f.Camera, f.Payload) },
		OnConnect: func() {
			lastErr = ""
			log.Printf("camera control: connected to SRT Bridge %s", a.Host)
			c.events.add("Connection for camera control made")
		},
		OnLost: func(err error) {
			c.net.Lost()
			if err.Error() != lastErr {
				lastErr = err.Error()
				log.Printf("camera control: no connection to SRT Bridge %s: %v", a.Host, err)
				c.events.add("No connection for camera control: " + err.Error())
			}
		},
	})
	c.mu.Lock()
	c.link = l
	c.mu.Unlock()
}

// save stores and carries out new settings; call with apply held.
func (c *cameraRoom) save(next camerasConfig) error {
	if err := next.validate(); err != nil {
		return err
	}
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
	c.connect()
	return nil
}

func (c *cameraRoom) setOn(on bool) error {
	c.apply.Lock()
	defer c.apply.Unlock()
	next := c.config()
	next.On = on
	return c.save(next)
}

const cameraRule = "fastvideo SRT receiver (cameras)"

// setAddresses gives the cameras their addresses here, all at once, so that Windows asks only once; "" = none.
// Adapter 0 = they only exist on this PC, and Windows is not asked at all.
func (c *cameraRoom) setAddresses(adapter int, addrs [camnet.Cameras]string) error {
	c.apply.Lock()
	defer c.apply.Unlock()
	old := c.config()
	next := camerasConfig{On: old.On}
	change := camnet.Change{Adapter: adapter, Script: filepath.Join(filepath.Dir(c.path), "camera-address.cmd")}
	ours := map[string]bool{}
	for _, k := range old.Cams {
		ours[k.Addr] = ours[k.Addr] || k.Added
	}
	same := true // on the adapter as it is, with the firewall rule: nothing to ask Windows for
	for i, a := range addrs {
		a = strings.TrimSpace(a)
		next.Cams[i].Addr = a
		same = same && a == old.Cams[i].Addr
		if a == "" {
			continue
		}
		if adapter == 0 {
			if !camnet.IsLoopback(a) {
				return errors.New("only for this PC: take addresses from 127.0.0.2 to 127.255.255.254")
			}
			continue
		}
		change.Add = append(change.Add, a)
		here := camnet.OnThisPC(a)
		next.Cams[i].Added = !here || ours[a]
		same = same && here
	}
	if err := next.validate(); err != nil {
		return err // before Windows is asked
	}
	for a, mine := range ours {
		if mine && !slices.Contains(change.Add, a) {
			change.Remove = append(change.Remove, a)
		}
	}
	next.Rule = len(change.Add) > 0
	if next.Rule || old.Rule {
		change.Rule = cameraRule
	}
	if !same || next.Rule != old.Rule {
		if err := change.Run(); err != nil {
			for i := range next.Cams { // what is on the adapter by now is remembered as ours
				k := &next.Cams[i]
				if k.Added && !ours[k.Addr] && camnet.OnThisPC(k.Addr) {
					c.save(next)
					break
				}
			}
			return err
		}
	}
	return c.save(next)
}

type cameraRoomState struct {
	camerasConfig
	HasLink  bool                 `json:"has_link"`
	Link     datalink.Status      `json:"link"`
	Net      camnet.ControlStatus `json:"net"`
	Adapters []camnet.Adapter     `json:"adapters,omitempty"`
}

func (c *cameraRoom) state(adapters bool) cameraRoomState {
	st := cameraRoomState{camerasConfig: c.config(), Net: c.net.Status()}
	if adapters {
		st.Adapters = camnet.Adapters()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st.HasLink = c.wanted != ""
	if c.link != nil {
		st.Link = c.link.Status()
	}
	return st
}

func (c *cameraRoom) handlers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cameras", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, c.state(r.URL.Query().Has("adapters")))
	})
	done := func(w http.ResponseWriter, err error) {
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, c.state(true))
	}
	mux.HandleFunc("PUT /api/cameras", sameOrigin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On bool `json:"on"`
		}
		if readBody(w, r, &in) {
			done(w, c.setOn(in.On))
		}
	}))
	mux.HandleFunc("POST /api/cameras/addresses", sameOrigin(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Adapter int                    `json:"adapter"`
			Addrs   [camnet.Cameras]string `json:"addrs"`
		}
		if readBody(w, r, &in) {
			done(w, c.setAddresses(in.Adapter, in.Addrs))
		}
	}))
}
