// API tester: a small window with buttons for everything the remote control of FastVideo Receiver understands
// (remote.go), as a Stream Deck or Companion would send it. It shows each command as an address, for Companion and for
// curl, and what the receiver answered. One file, runs on this PC or on another one in the network.
//
// The requests are sent by this program, not by the page: the receiver refuses web pages.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

//go:embed index.html
var page []byte

var version = "dev"

type request struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Path   string `json:"path"` // "/api/talk?mic=on"
	Key    string `json:"key"`
	Header bool   `json:"header"` // the password goes into the header instead of the address
}

type answer struct {
	Status int     `json:"status"` // 0 = no answer
	Text   string  `json:"text"`
	Ms     float64 `json:"ms"`
}

var client = &http.Client{
	Timeout:       3 * time.Second,
	Transport:     &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 20 * time.Second}, // no proxy
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (q request) address() (string, error) {
	host := strings.Trim(strings.TrimSpace(q.Host), "[]")
	if host == "" || strings.ContainsAny(host, "/?#@ ") || q.Port < 1 || q.Port > 65535 {
		return "", errors.New("address or port is wrong")
	}
	if !strings.HasPrefix(q.Path, "/api/") {
		return "", errors.New("a command begins with /api/")
	}
	a := "http://" + net.JoinHostPort(host, strconv.Itoa(q.Port)) + strings.ReplaceAll(q.Path, " ", "%20")
	if q.Key != "" && !q.Header {
		sep := "?"
		if strings.Contains(q.Path, "?") {
			sep = "&"
		}
		a += sep + "key=" + url.QueryEscape(q.Key)
	}
	return a, nil
}

func send(ctx context.Context, q request) answer {
	a, err := q.address()
	if err != nil {
		return answer{Text: err.Error()}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, a, nil)
	if err != nil {
		return answer{Text: "this is not a usable address"}
	}
	if q.Key != "" && q.Header {
		r.Header.Set("Authorization", "Bearer "+q.Key)
	}
	start := time.Now()
	resp, err := client.Do(r)
	ms := float64(time.Since(start).Microseconds()) / 1000
	if err != nil {
		text := "no answer: is the receiver running, are address and port right?"
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			text = "no answer within 3 s: wrong address, or a firewall blocks it"
		}
		return answer{Text: text, Ms: ms}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return answer{Status: resp.StatusCode, Text: strings.TrimSpace(string(b)), Ms: ms}
}

// newServer: the page and /send. Only the page itself, with its token, can send.
func newServer(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("t") != token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(bytes.Replace(page, []byte("{VERSION}"), []byte(version), 1))
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var q request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&q); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(send(r.Context(), q))
	})
	return mux
}

func fail(text string) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString("fastvideo API tester")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
	os.Exit(1)
}

func main() {
	listen := flag.String("headless", "", "no window, page on this address (for tests)")
	flag.Parse()
	addr := "127.0.0.1:0"
	if *listen != "" {
		addr = *listen
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fail(err.Error())
	}
	token := rand.Text()
	page := fmt.Sprintf("http://%s/?t=%s", ln.Addr(), token)
	if *listen != "" {
		fmt.Println(page)
		http.Serve(ln, newServer(token))
		return
	}
	go http.Serve(ln, newServer(token))
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:      filepath.Join(os.Getenv("LOCALAPPDATA"), "FastVideoReceiver", "ApiTester"),
		AutoFocus:     true,
		WindowOptions: webview2.WindowOptions{Title: "fastvideo API tester", IconId: 1, Width: 1180, Height: 900, Center: true},
	})
	if w == nil {
		fail("The window could not be opened. Is the Microsoft Edge WebView2 runtime installed?")
	}
	defer w.Destroy()
	w.Navigate(page)
	w.Run()
}
