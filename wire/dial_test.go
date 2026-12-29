package wire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// front lets calls through to a bridge; each one goes to how first, false = it is taken and never answered.
func front(t *testing.T, how func(n int32) bool) (Link, *atomic.Int32) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer 0123456789abcdef" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if c, err := websocket.Accept(w, r, nil); err == nil {
			c.Read(context.Background())
		}
	}))
	t.Cleanup(srv.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var calls atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n := calls.Add(1)
			go func() {
				defer c.Close()
				if !how(n) {
					io.Copy(io.Discard, c) // silent until the caller gives up
					return
				}
				to, err := net.Dial("tcp", srv.Listener.Addr().String())
				if err != nil {
					return
				}
				defer to.Close()
				go func() { io.Copy(to, c); to.Close() }()
				io.Copy(c, to)
			}()
		}
	}()
	sum := sha256.Sum256(srv.Certificate().Raw)
	l, err := ParseLink("fvtally://" + ln.Addr().String() + "/?key=0123456789abcdef&fp=" + hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	return l, &calls
}

func TestDialSecondCall(t *testing.T) {
	l, _ := front(t, func(n int32) bool { return n > 1 })
	began := time.Now()
	c, err := Dial(context.Background(), l, "/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if d := time.Since(began); d < 1900*time.Millisecond || d > 3*time.Second {
		t.Fatal("took", d)
	}
	// The end of the other call must not take this connection with it.
	time.Sleep(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte("x")); err != nil {
		t.Fatal(err)
	}
}

// A slow line still gets its time: the first call answers after 5 s, and so would each of the others.
func TestDialSlowLine(t *testing.T) {
	l, calls := front(t, func(int32) bool { time.Sleep(5 * time.Second); return true })
	c, err := Dial(context.Background(), l, "/control", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.CloseNow()
	if n := calls.Load(); n != 3 {
		t.Fatal(n, "calls")
	}
}

func TestDialRefused(t *testing.T) {
	l, _ := front(t, func(int32) bool { return true })
	l.Key = "wrong"
	began := time.Now()
	if _, err := Dial(context.Background(), l, "/control", nil); err == nil || !strings.Contains(err.Error(), "does not accept the key") || time.Since(began) > time.Second {
		t.Fatal(err, time.Since(began))
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	l.Host = ln.Addr().String()
	ln.Close()
	if _, err := Dial(context.Background(), l, "/control", nil); err == nil {
		t.Fatal("nobody is there")
	}
}

func TestDialLeavesNothing(t *testing.T) {
	l, _ := front(t, func(int32) bool { return false })
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()
	for range 5 {
		done := make(chan struct{}, 10)
		for range 10 {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				defer cancel()
				if _, err := Dial(ctx, l, "/control", nil); err == nil || err.Error() != "it does not answer" {
					t.Error(err)
				}
				done <- struct{}{}
			}()
		}
		for range 10 {
			<-done
		}
	}
	for end := time.Now().Add(3 * time.Second); runtime.NumGoroutine() > before+2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("50 calls leave %d goroutines", runtime.NumGoroutine()-before)
		}
	}
}
