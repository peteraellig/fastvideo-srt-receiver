package main

// SRT setup: one mode for the whole receiver. As caller every tile calls a listener (for example SRT Bridge); as
// listener every tile waits on its own UDP port for its caller (FastVideo Streamer calls this PC directly), which
// needs the port forwarding in the router, the Windows Firewall rule and the public address of this location.
// The public address is found as in FastVideo: STUN first, HTTPS when UDP to the internet is blocked.

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// stampLocked copies the SRT setup into every tile; a tile whose part changed is restarted by applyLocked.
func (e *Engine) stampLocked() {
	ls := linkSetup{Mode: e.cfg.SrtMode}
	if ls.Mode == "listener" {
		ls.Bind = e.cfg.ListenIP
		if e.cfg.ListenPorts == "mux" {
			ls.MuxPort, ls.MuxLatency = e.cfg.ListenPort, e.cfg.DefaultLatency
		}
	}
	// a caller tile may have its own key length; 0 = the one from SRT setup
	keyLen := func(own int) int {
		if ls.Mode == "listener" {
			return 0
		}
		if own != 0 {
			return own
		}
		return e.cfg.KeyLen
	}
	for i := range e.cfg.Receivers {
		r := &e.cfg.Receivers[i]
		r.linkSetup = ls
		r.linkSetup.KeyLen = keyLen(r.TileKeyLen)
	}
	for i := range e.cfg.Tiles {
		t := &e.cfg.Tiles[i]
		t.linkSetup = ls
		t.linkSetup.KeyLen = keyLen(t.TileKeyLen)
	}
}

// listenPortOf: the default listener port of a tile; receivers 0..3, the send tile after them.
func (c Config) listenPortOf(recv bool, i int) int {
	if recv {
		return c.ListenPort + i
	}
	return c.ListenPort + 4 + i
}

// SrtSetup is what the SRT setup window saves.
type SrtSetup struct {
	Mode           string `json:"mode"`
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Latency        int    `json:"latency"`
	Passphrase     string `json:"passphrase"`
	KeepPassphrase bool   `json:"keep_passphrase"`
	KeyLen         int    `json:"keylen"`
	ListenPort     int    `json:"listen_port"`
	ListenPorts    string `json:"listen_ports"` // "mux" or "separate"
	ListenIP       string `json:"listen_ip"`
}

// setSrt saves the SRT setup. Changing the mode also sets the ports of all tiles to the defaults of the new mode
// (listener: first port + tile number, caller: the default port), so no two listening tiles share a port.
func (e *Engine) setSrt(s SrtSetup) (string, error) {
	s.Host, s.ListenIP = strings.TrimSpace(s.Host), strings.TrimSpace(s.ListenIP)
	if s.Mode != "caller" && s.Mode != "listener" {
		return "", errors.New("the SRT mode must be caller or listener")
	}
	if err := checkDefaults(s.Host, s.Port, s.Latency); err != nil {
		return "", err
	}
	if s.Passphrase != "" && (len(s.Passphrase) < 10 || len(s.Passphrase) > 79) {
		return "", errors.New("the passphrase must have 10..79 characters (or stay empty)")
	}
	if s.KeyLen != 16 && s.KeyLen != 24 && s.KeyLen != 32 {
		return "", errors.New("the key length must be AES-128, AES-192 or AES-256")
	}
	if s.ListenPorts == "" {
		s.ListenPorts = "mux"
	}
	if s.ListenPorts != "mux" && s.ListenPorts != "separate" {
		return "", errors.New("listener ports: one for all (mux) or one per tile")
	}
	if s.ListenPort < 1 || s.ListenPort > 65535-4 {
		return "", errors.New("the listener port must be 1..65531 (with a port per tile, five follow from it)")
	}
	if s.ListenIP != "" {
		ip := net.ParseIP(s.ListenIP)
		if ip == nil || ip.To4() == nil {
			return "", errors.New("listen on: an IPv4 address of this PC, or all")
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.KeepPassphrase {
		s.Passphrase = e.cfg.DefaultPass
	}
	if s.Mode == "listener" && s.ListenPorts == "mux" {
		if err := muxIDProblem(e.cfg); err != nil {
			return "", fmt.Errorf("%v; give each tile its own stream ID first (or choose a port per tile)", err)
		}
	}
	note := ""
	if s.Mode != e.cfg.SrtMode {
		e.cfg.ListenPort = s.ListenPort
		for i := range e.cfg.Receivers {
			e.cfg.Receivers[i].Port = e.portFor(s.Mode, s.Port, true, i)
		}
		for i := range e.cfg.Tiles {
			e.cfg.Tiles[i].Port = e.portFor(s.Mode, s.Port, false, i)
		}
		if s.Mode == "listener" && s.ListenPorts == "mux" {
			note = fmt.Sprintf("Listener: all tiles wait on UDP %d, the stream ID chooses the tile.", s.ListenPort)
		} else if s.Mode == "listener" {
			note = fmt.Sprintf("Listener: the tiles wait on UDP %d-%d.", s.ListenPort, s.ListenPort+4)
		}
		if s.Mode == "listener" {
			if e.cfg.PublicIP == "" && e.publicIP == "" {
				go e.findPublicIP()
			}
		} else {
			note = fmt.Sprintf("Caller: all tiles call port %d.", s.Port)
		}
	}
	c := &e.cfg
	c.SrtMode, c.DefaultHost, c.DefaultPort, c.DefaultLatency, c.DefaultPass = s.Mode, s.Host, s.Port, s.Latency, s.Passphrase
	if s.Mode == "listener" && s.ListenPorts != c.ListenPorts && note == "" {
		note = map[string]string{"mux": fmt.Sprintf("All tiles wait on UDP %d, the stream ID chooses the tile.", s.ListenPort),
			"separate": "Each tile waits on its own port (see the table)."}[s.ListenPorts]
	}
	c.KeyLen, c.ListenPort, c.ListenIP, c.ListenPorts = s.KeyLen, s.ListenPort, s.ListenIP, s.ListenPorts
	e.applyLocked()
	return note, saveConfig(e.cfgPath, e.cfg)
}

func (e *Engine) defaultPassphrase() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg.DefaultPass
}

func (e *Engine) portFor(mode string, callerPort int, recv bool, i int) int {
	if mode == "listener" {
		return e.cfg.listenPortOf(recv, i)
	}
	return callerPort
}

// applyDefaults gives every tile the defaults of the present mode: caller host and port or its listener port,
// latency and passphrase. Names, stream IDs, inputs and outputs stay.
func (e *Engine) applyDefaults() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := &e.cfg
	listen := c.SrtMode == "listener"
	for i := range c.Receivers {
		r := &c.Receivers[i]
		r.Port, r.LatencyMs, r.Passphrase, r.TileKeyLen = e.portFor(c.SrtMode, c.DefaultPort, true, i), c.DefaultLatency, c.DefaultPass, 0
		if !listen {
			r.Host = c.DefaultHost
		}
	}
	for i := range c.Tiles {
		t := &c.Tiles[i]
		t.Port, t.LatencyMs, t.Passphrase, t.TileKeyLen = e.portFor(c.SrtMode, c.DefaultPort, false, i), c.DefaultLatency, c.DefaultPass, 0
		if !listen {
			t.Host = c.DefaultHost
		}
	}
	e.applyLocked()
	return saveConfig(e.cfgPath, e.cfg)
}

// ---- public address of this location ----

// setPublicIP stores the address (empty = ask at every start).
func (e *Engine) setPublicIP(ip string) error {
	ip = strings.TrimSpace(ip)
	if ip != "" && !publicIPv4(ip) {
		return errors.New("this is not a public IPv4 address (private, CGNAT 100.64.x.x and test ranges are not reachable from the internet)")
	}
	e.mu.Lock()
	e.cfg.PublicIP = ip
	err := saveConfig(e.cfgPath, e.cfg)
	empty := ip == "" && e.publicIP == ""
	e.mu.Unlock()
	if empty {
		go e.findPublicIP()
	}
	return err
}

// findPublicIP asks the internet in the background and keeps the answer as the active address.
func (e *Engine) findPublicIP() {
	r, err := detectPublicIP(context.Background())
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.publicErr = err.Error()
		log.Printf("public address: %v", err)
		return
	}
	e.publicIP, e.publicErr = r.IP, ""
	log.Printf("public address %s (%s)", r.IP, r.Method)
}

// detectNow is the Detect button: it answers with the address and also keeps it as the active one.
func (e *Engine) detectNow(ctx context.Context) (publicIPResult, error) {
	r, err := detectPublicIP(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.publicErr = err.Error()
		return r, err
	}
	e.publicIP, e.publicErr = r.IP, ""
	return r, nil
}

type publicIPResult struct {
	IP     string `json:"detected"`
	Method string `json:"method"`
}

func publicIPv4(text string) bool {
	ip, e := netip.ParseAddr(text)
	if e != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return false
		}
	}
	return true
}

func parseSTUNAddress(data, transaction []byte) (string, error) {
	if len(data) < 20 || binary.BigEndian.Uint16(data) != 0x0101 || binary.BigEndian.Uint32(data[4:]) != 0x2112a442 || string(data[8:20]) != string(transaction) {
		return "", errors.New("invalid STUN response")
	}
	end := 20 + int(binary.BigEndian.Uint16(data[2:]))
	if end > len(data) {
		return "", errors.New("truncated STUN response")
	}
	for p := 20; p+4 <= end; {
		kind, n := binary.BigEndian.Uint16(data[p:]), int(binary.BigEndian.Uint16(data[p+2:]))
		p += 4
		if p+n > end {
			return "", errors.New("truncated STUN attribute")
		}
		if (kind == 0x0020 || kind == 0x0001) && n >= 8 && data[p+1] == 1 {
			address := binary.BigEndian.Uint32(data[p+4:])
			if kind == 0x0020 {
				address ^= 0x2112a442
			}
			var raw [4]byte
			binary.BigEndian.PutUint32(raw[:], address)
			return net.IP(raw[:]).String(), nil
		}
		p += (n + 3) &^ 3
	}
	return "", errors.New("no IPv4 in STUN response")
}

func detectSTUN(ctx context.Context, address string) (string, error) {
	conn, e := (&net.Dialer{}).DialContext(ctx, "udp4", address)
	if e != nil {
		return "", e
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	request := make([]byte, 20)
	binary.BigEndian.PutUint16(request, 1)
	binary.BigEndian.PutUint32(request[4:], 0x2112a442)
	if _, e = rand.Read(request[8:]); e != nil {
		return "", e
	}
	if _, e = conn.Write(request); e != nil {
		return "", e
	}
	data := make([]byte, 2048)
	n, e := conn.Read(data)
	if e != nil {
		return "", e
	}
	return parseSTUNAddress(data[:n], request[8:])
}

func detectPublicIP(ctx context.Context) (publicIPResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if ip, e := detectSTUN(ctx, "stun.cloudflare.com:3478"); e == nil && publicIPv4(ip) {
		return publicIPResult{ip, "STUN"}, nil
	}
	// IPv4 HTTPS also works at locations where outbound UDP/STUN is unavailable.
	transport := &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp4", address)
	}, TLSHandshakeTimeout: 2 * time.Second, ResponseHeaderTimeout: 2 * time.Second}
	defer transport.CloseIdleConnections()
	request, _ := http.NewRequestWithContext(ctx, "GET", "https://api4.ipify.org", nil)
	response, e := (&http.Client{Transport: transport, Timeout: 3 * time.Second}).Do(request)
	if e != nil {
		if errors.Is(e, syscall.Errno(10013)) {
			return publicIPResult{}, errors.New("Windows blocked network access. Allow fastvideo-receiver.exe in your firewall (including GlassWire), or enter the public IPv4 address by hand")
		}
		return publicIPResult{}, fmt.Errorf("public IPv4 detection failed via STUN and HTTPS: %w", e)
	}
	defer response.Body.Close()
	data, e := io.ReadAll(io.LimitReader(response.Body, 65))
	ip := strings.TrimSpace(string(data))
	if e != nil || response.StatusCode != 200 || len(data) > 64 || !publicIPv4(ip) {
		return publicIPResult{}, errors.New("the detection did not return a public IPv4 address")
	}
	return publicIPResult{ip, "HTTPS"}, nil
}

// ---- local addresses ----

type LocalIP struct {
	IP      string `json:"ip"`
	Adapter string `json:"adapter"`
}

// localIPs: the IPv4 addresses of this PC on adapters that are up (to choose where to listen).
func localIPs() []LocalIP {
	var l []LocalIP
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				l = append(l, LocalIP{n.IP.String(), i.Name})
			}
		}
	}
	return l
}

// routeIP: the local address Windows uses toward the internet, which the router forwards to. Opening a UDP socket
// sends nothing; it only asks for the route.
func routeIP() string {
	c, err := net.Dial("udp4", "1.1.1.1:53")
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

// SrtState is the SRT setup as the interface shows it (the passphrase only as "stored").
type SrtState struct {
	Mode        string     `json:"mode"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Latency     int        `json:"latency"`
	HasPass     bool       `json:"has_passphrase"`
	KeyLen      int        `json:"keylen"`
	ListenPort  int        `json:"listen_port"`
	ListenPorts string     `json:"listen_ports"`
	ListenIP    string     `json:"listen_ip"`
	PublicIP    string     `json:"public_ip"`     // saved, empty = automatic
	ActiveIP    string     `json:"active_public"` // saved or detected
	PublicErr   string     `json:"public_error"`
	ForwardTo   string     `json:"forward_to"` // local address the router forwards to
	LocalIPs    []LocalIP  `json:"local_ips"`
	IPv6        []IPv6Addr `json:"ipv6"` // public IPv6 addresses of this PC (callers with IPv6 call them directly)
}

func (e *Engine) srtStateLocked() SrtState {
	c := e.cfg
	s := SrtState{Mode: c.SrtMode, Host: c.DefaultHost, Port: c.DefaultPort, Latency: c.DefaultLatency, HasPass: c.DefaultPass != "",
		KeyLen: c.KeyLen, ListenPort: c.ListenPort, ListenPorts: c.ListenPorts, ListenIP: c.ListenIP, PublicIP: c.PublicIP, ActiveIP: c.PublicIP,
		PublicErr: e.publicErr, ForwardTo: c.ListenIP, LocalIPs: e.locals, IPv6: e.ipv6}
	if s.ActiveIP == "" {
		s.ActiveIP = e.publicIP
	}
	if s.ForwardTo == "" {
		s.ForwardTo = e.route
	}
	return s
}

// watchAddresses refreshes the local addresses every few seconds (not at every state request).
func (e *Engine) watchAddresses() {
	for {
		l, r, v6 := localIPs(), routeIP(), globalIPv6()
		e.mu.Lock()
		e.locals, e.route, e.ipv6 = l, r, v6
		e.mu.Unlock()
		time.Sleep(5 * time.Second)
	}
}
