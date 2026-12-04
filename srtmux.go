package main

// Mux: all listening tiles share one UDP port, as in SRT Bridge. The caller's stream ID tells which tile a call is
// for; libsrt asks in the handshake (srtListen check), and the tile then answers "one caller at a time" and its
// passphrase (srtLink.check). One port means one forwarding in the router and one port in the firewall.

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
)

type muxPort struct {
	addr    string
	host    string
	port    int
	latency int
	ln      *srtListener
	links   map[string]*srtLink // by stream ID
}

var (
	muxMu    sync.Mutex
	muxPorts = map[string]*muxPort{} // by local address
)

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
		p = &muxPort{addr: addr, host: l.host, port: l.port, links: map[string]*srtLink{}}
	}
	if o := p.links[l.streamID]; o != nil && o != l {
		return fmt.Errorf("stream ID %q is also used by %s", l.streamID, o.who)
	}
	if p.ln != nil && p.latency != latency {
		old := p.ln
		p.ln = nil // its accept loop sees that p.ln is no longer the listener and ends
		// Closed without muxMu (its handshake check takes muxMu), and before the new one binds the same port.
		muxMu.Unlock()
		old.Close()
		muxMu.Lock()
	}
	if p.ln == nil {
		ln, err := p.open(latency)
		if err != nil {
			return err
		}
		p.ln, p.latency = ln, latency
		log.Printf("mux: listening on %s for all tiles (stream ID chooses the tile)", addr)
		go p.accept(ln)
	}
	muxPorts[addr] = p
	p.links[l.streamID] = l
	return nil
}

func (p *muxPort) open(latency int) (*srtListener, error) {
	return srtListen(p.host, p.port, srtOptions{LatencyMs: latency}, func(id, peer string) (string, int) {
		muxMu.Lock()
		l := p.links[id]
		muxMu.Unlock()
		if l == nil {
			log.Printf("mux %s: caller %s (stream id %q) turned away: no tile has this stream ID", p.addr, peer, id)
			return "", srtRejNotFound
		}
		return l.check(id, peer)
	})
}

// muxUnregister takes a tile off its port; the last one closes the port.
func muxUnregister(addr string, l *srtLink) {
	var ln *srtListener
	muxMu.Lock()
	p := muxPorts[addr]
	if p != nil && p.links[l.streamID] == l {
		delete(p.links, l.streamID)
		if len(p.links) == 0 {
			ln, p.ln = p.ln, nil
			delete(muxPorts, addr)
			log.Printf("mux: %s closed", addr)
		}
	}
	muxMu.Unlock()
	if ln != nil {
		ln.Close() // after muxMu: its handshake check takes muxMu
	}
}

func (p *muxPort) accept(ln *srtListener) {
	for {
		conn, id, err := ln.Accept()
		if err != nil {
			muxMu.Lock()
			current := p.ln == ln
			if current { // ended by the library, not by us: open it again while tiles wait
				p.ln = nil
			}
			n := len(p.links)
			muxMu.Unlock()
			if current {
				ln.Close()
				if n > 0 {
					log.Printf("mux: %s ended (%v), opening again", p.addr, err)
					go p.reopen()
				}
			}
			return
		}
		muxMu.Lock()
		l := p.links[id]
		muxMu.Unlock()
		if l == nil { // the tile left between handshake and accept
			conn.Close()
			continue
		}
		l.take(conn)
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
		ln, err := p.open(p.latency)
		if err == nil {
			p.ln = ln
			go p.accept(ln)
			muxMu.Unlock()
			return
		}
		muxMu.Unlock()
	}
}
