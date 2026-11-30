package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	srt "github.com/datarhei/gosrt"
)

// srtLink opens the SRT connections of one tile, as caller (dials the listener, for example SRT Bridge) or as
// listener (waits for a caller, for example FastVideo Streamer calling this PC directly). A listener either shares
// one port with the other tiles (mux, the stream ID chooses the tile; srtmux.go) or has a port of its own. It takes
// one connection at a time; further callers are turned away while one is connected.
// Lock order: l.mu before muxMu.
type srtLink struct {
	who      string // "receiver 2", "send tile", for the log
	listen   bool
	mux      bool   // listener on the shared port
	host     string // caller: the listener's address; listener: local address to bind, empty = all
	port     int
	streamID string // own port: empty = any stream ID; mux: the tile's key
	pass     string
	keyLen   int // caller with passphrase: 16, 24 or 32; a listener takes what the caller uses
	latency  int

	mu         sync.Mutex
	ln         srt.Listener
	registered bool // mux: on the shared port
	closed     bool
	conns      chan srt.Conn
	busy       atomic.Bool
}

var errStopped = errors.New("stopped")

func newSrtLink(who string, ls linkSetup, host string, port int, streamID, pass string, latency int) *srtLink {
	l := &srtLink{who: who, listen: ls.Mode == "listener", host: ls.linkHost(host), port: port, streamID: streamID, pass: pass,
		keyLen: ls.KeyLen, latency: latency, conns: make(chan srt.Conn, 1)}
	if l.listen && ls.MuxPort > 0 {
		l.mux, l.port, l.latency = true, ls.MuxPort, ls.MuxLatency
	}
	return l
}

func (l *srtLink) config() srt.Config {
	c := srt.DefaultConfig()
	lat := time.Duration(l.latency) * time.Millisecond
	c.ReceiverLatency, c.PeerLatency = lat, lat
	return c
}

// bindAddr: the listener's local address; empty host = all interfaces, IPv4 and IPv6 (as SRT Bridge).
// Not 0.0.0.0: Windows resolves "localhost" to ::1 first, and a caller with "localhost" never reached
// an IPv4-only listener.
func (l *srtLink) bindAddr() string {
	if l.host == "" {
		return net.JoinHostPort("", fmt.Sprint(l.port))
	}
	return targetAddr(l.host, l.port)
}

// connect returns the next connection and the peer's address. A caller dials once (the tile retries);
// a listener waits until a caller is accepted or quit closes.
func (l *srtLink) connect(quit <-chan struct{}) (srt.Conn, string, error) {
	if !l.listen {
		c := l.config()
		c.StreamId, c.Passphrase = l.streamID, l.pass
		if l.keyLen == 24 || l.keyLen == 32 {
			c.PBKeylen = l.keyLen
		}
		conn, err := srt.Dial("srt", targetAddr(l.host, l.port), c)
		if err != nil {
			return nil, "", err
		}
		return conn, targetAddr(l.host, l.port), nil
	}
	if err := l.ensureListener(); err != nil {
		return nil, "", err
	}
	select {
	case conn := <-l.conns:
		return conn, conn.RemoteAddr().String(), nil
	case <-quit:
		return nil, "", errStopped
	}
}

// release: the connection ended, the listener takes the next caller.
func (l *srtLink) release() { l.busy.Store(false) }

// close ends the listener or leaves the shared port (and closes a connection accepted but not yet taken).
// The tile closes its own connection.
func (l *srtLink) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.ln != nil {
		l.ln.Close()
		l.ln = nil
	}
	if l.registered {
		muxUnregister(l.bindAddr(), l)
		l.registered = false
	}
	select {
	case conn := <-l.conns:
		conn.Close()
	default:
	}
}

func (l *srtLink) ensureListener() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return errStopped
	}
	if l.mux {
		if l.registered {
			return nil
		}
		if err := muxRegister(l.bindAddr(), l.latency, l); err != nil {
			return err
		}
		l.registered = true
		log.Printf("%s: waits on the shared port %s for stream id %q", l.who, l.bindAddr(), l.streamID)
		return nil
	}
	if l.ln != nil {
		return nil
	}
	ln, err := srt.Listen("srt", l.bindAddr(), l.config())
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %v", l.bindAddr(), err)
	}
	l.ln = ln
	log.Printf("%s: listening on %s", l.who, l.bindAddr())
	go l.accept(ln)
	return nil
}

// accept serves the tile's own port.
func (l *srtLink) accept(ln srt.Listener) {
	for {
		req, err := ln.Accept2()
		if err != nil {
			l.mu.Lock()
			if l.ln == ln { // closed by the library, not by close(): listen again at the next connect
				l.ln = nil
			}
			l.mu.Unlock()
			return
		}
		if l.streamID != "" && req.StreamId() != l.streamID {
			log.Printf("%s: caller %s (stream id %q) turned away: this tile expects stream id %q", l.who, req.RemoteAddr(), req.StreamId(), l.streamID)
			req.Reject(srt.REJX_NOTFOUND)
			continue
		}
		l.offer(req)
	}
}

// offer checks a call meant for this tile (passphrase, one caller at a time) and hands the connection over.
func (l *srtLink) offer(req srt.ConnRequest) {
	from, id := req.RemoteAddr().String(), req.StreamId()
	reject := func(r srt.RejectionReason, why string) {
		log.Printf("%s: caller %s (stream id %q) turned away: %s", l.who, from, id, why)
		req.Reject(r)
	}
	switch {
	case l.pass != "" && !req.IsEncrypted():
		reject(srt.REJ_UNSECURE, "no passphrase")
		return
	case l.pass == "" && req.IsEncrypted():
		reject(srt.REJ_UNSECURE, "encrypted, but this tile has no passphrase")
		return
	case l.pass != "" && req.SetPassphrase(l.pass) != nil:
		reject(srt.REJ_BADSECRET, "wrong passphrase")
		return
	case !l.busy.CompareAndSwap(false, true):
		reject(srt.REJX_CONFLICT, "another caller is connected")
		return
	}
	conn, err := req.Accept()
	if err != nil {
		l.busy.Store(false)
		log.Printf("%s: accepting %s failed: %v", l.who, from, err)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		conn.Close()
		return
	}
	l.conns <- conn // room for one: busy keeps a second one out
}
