package main

import (
	"errors"
	"log"
	"sync"
	"sync/atomic"
)

// srtLink opens the SRT connections of one tile on libsrt (srtlib.go), as caller (dials the listener, for example
// SRT Bridge) or as listener (waits for a caller, for example FastVideo Sender calling this PC directly). A listener
// either shares one port with the other tiles (mux, the stream ID chooses the tile; srtmux.go) or has a port of its
// own. It takes one connection at a time; further callers are turned away in the handshake while one is connected.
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
	sndBuf   int // caller: send buffer in bytes (send tiles), 0 = libsrt default

	mu         sync.Mutex
	ln         *srtListener
	registered bool // mux: on the shared port
	closed     bool
	conns      chan *srtConn
	busy       atomic.Bool
}

var errStopped = errors.New("stopped")

func newSrtLink(who string, ls linkSetup, host string, port int, streamID, pass string, latency int) *srtLink {
	l := &srtLink{who: who, listen: ls.Mode == "listener", host: ls.linkHost(host), port: port, streamID: streamID, pass: pass,
		keyLen: ls.KeyLen, latency: latency, conns: make(chan *srtConn, 1)}
	if l.listen && ls.MuxPort > 0 {
		l.mux, l.port, l.latency = true, ls.MuxPort, ls.MuxLatency
	}
	return l
}

// bindAddr: the listener's local address as text (key of the shared ports); empty host = all interfaces.
func (l *srtLink) bindAddr() string { return targetAddr(l.host, l.port) }

// connect returns the next connection and the peer's address. A caller dials once (the tile retries);
// a listener waits until a caller is accepted or quit closes.
func (l *srtLink) connect(quit <-chan struct{}) (*srtConn, string, error) {
	if !l.listen {
		conn, err := srtDial(l.host, l.port, srtOptions{LatencyMs: l.latency, StreamID: l.streamID, Passphrase: l.pass,
			KeyLen: l.keyLen, SndBuf: l.sndBuf}, quit)
		if err != nil {
			return nil, "", err
		}
		return conn, conn.Peer(), nil
	}
	if err := l.ensureListener(); err != nil {
		return nil, "", err
	}
	select {
	case conn := <-l.conns:
		return conn, conn.Peer(), nil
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
	ln, err := srtListen(l.host, l.port, srtOptions{LatencyMs: l.latency}, func(id, peer string) (string, int) {
		if l.streamID != "" && id != l.streamID {
			log.Printf("%s: caller %s (stream id %q) turned away: this tile expects stream id %q", l.who, peer, id, l.streamID)
			return "", srtRejNotFound
		}
		return l.check(id, peer)
	})
	if err != nil {
		return err
	}
	l.ln = ln
	log.Printf("%s: listening on %s", l.who, l.bindAddr())
	go l.accept(ln)
	return nil
}

// check runs in the handshake of a call meant for this tile: one caller at a time, and the passphrase this call
// needs. libsrt itself turns away a wrong passphrase and a call with or without encryption that does not match.
func (l *srtLink) check(id, peer string) (string, int) {
	if l.busy.Load() {
		log.Printf("%s: caller %s (stream id %q) turned away: another caller is connected", l.who, peer, id)
		return "", srtRejConflict
	}
	return l.pass, 0
}

// accept serves the tile's own port.
func (l *srtLink) accept(ln *srtListener) {
	for {
		conn, _, err := ln.Accept()
		if err != nil {
			l.mu.Lock()
			if l.ln == ln { // ended by the library, not by close(): listen again at the next connect
				l.ln = nil
				ln.Close()
			}
			l.mu.Unlock()
			return
		}
		l.take(conn)
	}
}

// take hands an accepted connection to the tile (room for one: busy keeps a second one out).
func (l *srtLink) take(conn *srtConn) {
	if !l.busy.CompareAndSwap(false, true) {
		log.Printf("%s: caller %s turned away: another caller is connected", l.who, conn.Peer())
		conn.Close()
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		conn.Close()
		return
	}
	l.conns <- conn
}
