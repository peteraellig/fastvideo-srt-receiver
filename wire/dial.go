package wire

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const (
	dialLimit = 8 * time.Second // slow mobile networks need it
	callAgain = 2 * time.Second
)

// Dial calls the bridge of the link; path is /tally or /control. A call that began while the line was dead may hang long
// after the line is back. So every 2 s without an answer another one is made next to it, and the first that works counts.
func Dial(ctx context.Context, l Link, path string, h http.Header) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialLimit)
	defer cancel()
	type result struct {
		c      *websocket.Conn
		answer bool
		err    error
	}
	results := make(chan result)
	calls := 0
	call := func() {
		calls++
		go func() {
			var r result
			r.c, r.answer, r.err = dialOnce(ctx, l, path, h.Clone())
			select {
			case results <- r:
			case <-ctx.Done():
				if r.c != nil {
					r.c.CloseNow()
				}
			}
		}()
	}
	call()
	again := time.NewTicker(callAgain)
	defer again.Stop()
	for {
		select {
		case r := <-results:
			// The bridge said no, or nobody is left who could still get through.
			if calls--; r.err == nil || r.answer || calls == 0 {
				return r.c, r.err
			}
		case <-again.C:
			call()
		case <-ctx.Done():
			return nil, plain(ctx.Err())
		}
	}
}

// dialOnce: answer = the bridge itself refused, another call would get the same.
func dialOnce(ctx context.Context, l Link, path string, h http.Header) (c *websocket.Conn, answer bool, err error) {
	conf := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	if l.FP != nil {
		conf.InsecureSkipVerify = true // the fingerprint of the link decides instead of an authority
		conf.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				if sum := sha256.Sum256(cs.PeerCertificates[0].Raw); subtle.ConstantTimeCompare(sum[:], l.FP) == 1 {
					return nil
				}
			}
			return errOther
		}
	}
	// The transport goes on with a connection after its request was given up, without any limit while the other side is
	// silent. So the connections are ended here.
	var mu sync.Mutex
	var open []net.Conn
	over := false
	dial := func(_ context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		if over {
			c.Close()
			return nil, net.ErrClosed
		}
		open = append(open, c)
		return c, nil
	}
	defer func() {
		if err == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		over = true
		for _, c := range open {
			c.Close()
		}
	}()
	tr := &http.Transport{TLSClientConfig: conf, Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true, DialContext: dial}
	if h == nil {
		h = http.Header{}
	}
	h.Set("Authorization", "Bearer "+l.Key)
	c, res, err := websocket.Dial(ctx, "wss://"+l.Host+path, &websocket.DialOptions{HTTPClient: &http.Client{Transport: tr}, HTTPHeader: h})
	if err != nil {
		if res != nil && res.StatusCode != http.StatusSwitchingProtocols {
			text := ""
			if res.Body != nil {
				b, _ := io.ReadAll(io.LimitReader(res.Body, 120))
				text = strings.TrimSpace(string(b))
			}
			if res.StatusCode == http.StatusUnauthorized {
				return nil, true, errors.New("the tally bridge does not accept the key of the link")
			}
			return nil, true, fmt.Errorf("the tally bridge answered %d %s", res.StatusCode, text)
		}
		return nil, false, plain(err)
	}
	return c, false, nil
}

var errOther = errors.New("this is not the tally bridge of the link")

// Failure says in words what happened; Cause is what the network said, for the log.
type Failure struct {
	Text  string
	Cause error
}

func (f *Failure) Error() string { return f.Text }
func (f *Failure) Unwrap() error { return f.Cause }

// plain takes what matters to the user out of the error of the network.
func plain(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, errOther):
		return errOther
	case errors.As(err, &cert):
		return &Failure{"the certificate of the tally server is not accepted, is the clock of this computer right?", err}
	case errors.Is(err, syscall.Errno(10061)), errors.Is(err, syscall.ECONNREFUSED): // Windows: WSAECONNREFUSED
		return &Failure{"the tally server refuses the call", err}
	case errors.Is(err, syscall.Errno(10051)), errors.Is(err, syscall.Errno(10065)), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return &Failure{"there is no way to it, is there internet?", err}
	case errors.Is(err, syscall.Errno(10060)):
		return &Failure{"it does not answer", err}
	case errors.Is(err, syscall.Errno(10013)): // Windows: WSAEACCES
		return errors.New("a firewall on this computer blocks this program")
	case errors.As(err, &dns):
		return errors.New("its name is not found, is there internet?")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("it does not answer")
	}
	return &Failure{"the connection failed, calling again", err}
}
