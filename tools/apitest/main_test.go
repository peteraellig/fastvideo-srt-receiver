package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestSend(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r; http.Error(w, "nope", 409) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	q := request{Host: "127.0.0.1", Port: port, Path: "/api/talk?mic=on", Key: "a&b"}
	if a := send(t.Context(), q); a.Status != 409 || a.Text != "nope" || got.URL.Query().Get("key") != "a&b" || got.URL.Query().Get("mic") != "on" {
		t.Error(a, got.URL)
	}
	if got.Header.Get("Origin") != "" || got.Header.Get("Sec-Fetch-Site") != "" {
		t.Error("looks like a web page", got.Header)
	}
	q.Header = true
	if send(t.Context(), q); got.URL.Query().Has("key") || got.Header.Get("Authorization") != "Bearer a&b" {
		t.Error(got.URL, got.Header)
	}
	for _, bad := range []request{{Host: "x/y", Port: 1, Path: "/api/talk"}, {Host: "", Port: 1, Path: "/api/talk"}, {Host: "a", Port: 0, Path: "/api/talk"}, {Host: "a", Port: 1, Path: "/x"}} {
		if a := send(t.Context(), bad); a.Status != 0 || a.Text == "" {
			t.Error(bad, a)
		}
	}
}

func TestOnlyThePage(t *testing.T) {
	h := newServer("tok")
	for _, x := range []struct {
		method, url, token string
		want               int
	}{{"GET", "/", "", 403}, {"GET", "/?t=tok", "", 200}, {"POST", "/send", "", 403}, {"POST", "/send", "tok", 200}} {
		r := httptest.NewRequest(x.method, x.url, strings.NewReader("{}"))
		r.Header.Set("X-Token", x.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != x.want {
			t.Errorf("%+v: %d", x, w.Code)
		}
	}
}
