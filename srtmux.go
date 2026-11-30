package main

// Mux: all listening tiles share one UDP port, as in SRT Bridge. The caller's stream ID tells which tile a call is
// for; each tile then checks passphrase and "one caller at a time" itself (srtLink.offer). One port means one
// forwarding in the router and one port in the firewall.

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	srt "github.com/datarhei/gosrt"
)

type muxPort struct {
	addr    string
	latency int
	ln      srt.Listener
	links   map[string]*srtLink // by stream ID
}

var (
	muxMu    sync.Mutex
	muxPorts = map[string]*muxPort{} // by local address
)

func muxConfig(latency int) srt.Config {
	c := srt.DefaultConfig()
	lat := time.Duration(latency) * time.Millisecond
	c.ReceiverLatency, c.PeerLatency = lat, lat
	return c
}

// muxRegister adds a tile to the shared port of addr and opens it when it is the first one. A different latency
// opens the port anew (all tiles have the same latency in mux mode, so this only happens while they restart).
func muxRegister(addr string, latency int, l *srtLink) error {
	if l.streamID == "" {
		return errors.New("one port for all (mux): this tile needs its own stream ID")
	}
	muxMu.Lock()
	defer muxMu.Unlock()
	p := muxPorts[addr]
	if p == nil {
		p = &muxPort{addr: addr, links: map[string]*srtLink{}}
	}
	if o := p.links[l.streamID]; o != nil && o != l {
		return fmt.Errorf("stream ID %q is also used by %s", l.streamID, o.who)
	}
	if p.ln != nil && p.latency != latency {
		p.ln.Close() // its accept loop sees that p.ln is no longer the listener and ends
		p.ln = nil
	}
	if p.ln == nil {
		ln, err := srt.Listen("srt", addr, muxConfig(latency))
		if err != nil {
			return fmt.Errorf("cannot listen on %s: %v", addr, err)
		}
		p.ln, p.latency = ln, latency
		log.Printf("mux: listening on %s for all tiles (stream ID chooses the tile)", addr)
		go p.accept(ln)
	}
	muxPorts[addr] = p
	p.links[l.streamID] = l
	return nil
}

// muxUnregister takes a tile off its port; the last one closes the port.
func muxUnregister(addr string, l *srtLink) {
	muxMu.Lock()
	defer muxMu.Unlock()
	p := muxPorts[addr]
	if p == nil || p.links[l.streamID] != l {
		return
	}
	delete(p.links, l.streamID)
	if len(p.links) == 0 {
		if p.ln != nil {
			p.ln.Close()
		}
		delete(muxPorts, addr)
		log.Printf("mux: %s closed", addr)
	}
}

func (p *muxPort) accept(ln srt.Listener) {
	for {
		req, err := ln.Accept2()
		if err != nil {
			muxMu.Lock()
			current := p.ln == ln
			if current { // closed by the library, not by us: open it again while tiles wait
				p.ln = nil
			}
			n := len(p.links)
			muxMu.Unlock()
			if current && n > 0 {
				log.Printf("mux: %s ended (%v), opening again", p.addr, err)
				go p.reopen()
			}
			return
		}
		id := req.StreamId()
		muxMu.Lock()
		l := p.links[id]
		muxMu.Unlock()
		if l == nil {
			log.Printf("mux %s: caller %s (stream id %q) turned away: no tile has this stream ID", p.addr, req.RemoteAddr(), id)
			req.Reject(srt.REJX_NOTFOUND)
			continue
		}
		l.offer(req)
	}
}

func (p *muxPort) reopen() {
	for {
		time.Sleep(time.Second)
		muxMu.Lock()
		if muxPorts[p.addr] != p || len(p.links) == 0 || p.ln != nil {
			muxMu.Unlock()
			return
		}
		ln, err := srt.Listen("srt", p.addr, muxConfig(p.latency))
		if err == nil {
			p.ln = ln
			go p.accept(ln)
			muxMu.Unlock()
			return
		}
		muxMu.Unlock()
	}
}
