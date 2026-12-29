package main

// Where the tally comes from: vMix (TCP), ATEM (UDP), TSL UMD 5.0 (UDP), HTTP commands (Companion) or digital inputs
// (tallyinputs.go). vMix and ATEM are as in source.go of FastVideo Tally: correct both. Taken over from
// CameraTally TX (Arduino, C:\Users\...\Documents\Arduino\CameraTally_TX), with two differences:
//   - ATEM: silence for 3 s starts the greeting anew. There the connection stayed dead after a restart of the mixer.
//   - TSL: the state is kept per display. There a packet about one camera cleared the others.
//
// A source reports which mixer inputs are on program or preview; the matrix (control.go) makes cameras of it.

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	onProgram = 1
	onPreview = 2
	maxInput  = 1000
)

// inputTally: input number -> onProgram | onPreview; inputs that are off are not in it.
type inputTally map[int]byte

// report is called with every news of the source. ok = the mixer is there; text says it in words.
type report func(ok bool, text string, inputs inputTally)

// runSource works until ctx ends.
func runSource(ctx context.Context, c ControlConfig, remote *remoteServer, tell report) {
	switch c.Source {
	case "vmix":
		again(ctx, tell, func(tell report) error { return vmixSession(ctx, hostPort(c.VmixAddr, 8099), tell) })
	case "atem":
		again(ctx, tell, func(tell report) error { return atemSession(ctx, hostPort(c.AtemAddr, 9910), tell) })
	case "tsl":
		again(ctx, tell, func(tell report) error { return tslSession(ctx, c.TslPort, c.TslFirst, tell) })
	case "http":
		again(ctx, tell, func(tell report) error { return httpSession(ctx, remote, tell) })
	case "inputs":
		box := newContacts()
		again(ctx, tell, func(tell report) error { return box.session(ctx, c.InputsActive, tell) })
	default:
		tell(false, "no source chosen", nil)
	}
}

// again: a connection that held is replaced at once, the lamps are dark until then. After an attempt that failed it waits.
func again(ctx context.Context, tell report, session func(report) error) {
	for ctx.Err() == nil {
		began, stood := time.Now(), false
		err := session(func(ok bool, text string, in inputTally) {
			stood = stood || ok
			tell(ok, text, in)
		})
		if ctx.Err() != nil {
			return
		}
		tell(false, err.Error(), nil)
		if stood && time.Since(began) > 3*time.Second {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func hostPort(addr string, port int) string {
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	return net.JoinHostPort(strings.Trim(addr, "[]"), strconv.Itoa(port))
}

// ---- vMix: TCP API ----

const vmixSilence = 2 * time.Second

func vmixSession(ctx context.Context, addr string, tell report) error {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("vMix does not answer on %s", addr)
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if _, err := c.Write([]byte("SUBSCRIBE TALLY\r\nTALLY\r\n")); err != nil {
		return err
	}
	// Changes come by themselves; asking as well shows whether vMix is still there.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				c.SetWriteDeadline(time.Now().Add(vmixSilence))
				if _, err := c.Write([]byte("TALLY\r\n")); err != nil {
					return
				}
			}
		}
	}()
	r := bufio.NewReader(c)
	last := time.Now()
	for {
		c.SetReadDeadline(last.Add(vmixSilence))
		line, err := r.ReadString('\n')
		if err != nil {
			return fmt.Errorf("connection to vMix lost (%s)", addr)
		}
		if in, ok := parseVmixTally(line); ok {
			last = time.Now()
			tell(true, "vMix connected", in)
		} else if len(line) > 1<<16 {
			return errors.New("this is not vMix")
		}
	}
}

// vmixNames asks once for the names of the inputs, on a connection of its own: the answer is long.
func vmixNames(ctx context.Context, addr string) (map[int]string, error) {
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write([]byte("XML\r\n")); err != nil {
		return nil, err
	}
	r := bufio.NewReader(io.LimitReader(c, 16<<20))
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, ok := strings.CutPrefix(strings.TrimSpace(line), "XML ") // before it comes "VERSION OK ..."
		if !ok {
			continue
		}
		n, err := strconv.Atoi(size)
		if err != nil || n < 0 || n > 16<<20 {
			return nil, errors.New("vMix answered something else")
		}
		var doc struct {
			Inputs []struct {
				Number int    `xml:"number,attr"`
				Title  string `xml:"title,attr"`
			} `xml:"inputs>input"`
		}
		if err := xml.NewDecoder(io.LimitReader(r, int64(n))).Decode(&doc); err != nil {
			return nil, err
		}
		names := map[int]string{}
		for _, i := range doc.Inputs {
			names[i.Number] = i.Title
		}
		return names, nil
	}
}

// parseVmixTally reads "TALLY OK 0121...": one digit per input, 0 off, 1 program, 2 preview.
func parseVmixTally(line string) (inputTally, bool) {
	digits, ok := strings.CutPrefix(strings.TrimSpace(line), "TALLY OK ")
	if !ok {
		return nil, false
	}
	in := inputTally{}
	for i, d := range digits {
		switch d {
		case '1':
			in[i+1] = onProgram
		case '2':
			in[i+1] = onPreview
		case '3':
			in[i+1] = onProgram | onPreview
		}
	}
	return in, true
}

// ---- ATEM: the UDP protocol of the switchers ----

const (
	atemAckRequest = 0x01
	atemHello      = 0x02
	atemAck        = 0x10
	atemSilence    = 3 * time.Second
	atemGap        = 1500 * time.Millisecond // so long the ATEM may take to repeat a lost packet
)

func atemHeader(cmd byte, length int, session, packet uint16) []byte {
	b := make([]byte, length)
	binary.BigEndian.PutUint16(b, uint16(cmd)<<11|uint16(length))
	binary.BigEndian.PutUint16(b[2:], session)
	binary.BigEndian.PutUint16(b[4:], packet)
	return b
}

func atemSession(ctx context.Context, addr string, tell report) error {
	c, err := net.Dial("udp", addr)
	if err != nil {
		return fmt.Errorf("ATEM address %s: %v", addr, err)
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	hello := atemHeader(atemHello, 20, 0x53ab, 0)
	hello[9], hello[12] = 0x3a, 0x01
	if _, err := c.Write(hello); err != nil {
		return fmt.Errorf("the ATEM does not answer on %s", addr)
	}
	st := atemState{in: inputTally{}}
	var order atemOrder
	var gap time.Time // since then a packet is missing
	buf := make([]byte, 2048)
	answered := false
	for {
		end := time.Now().Add(atemSilence)
		if !gap.IsZero() {
			end = gap.Add(atemGap)
		}
		c.SetReadDeadline(end)
		n, err := c.Read(buf)
		if err != nil {
			if answered {
				return fmt.Errorf("connection to the ATEM lost (%s)", addr)
			}
			return fmt.Errorf("the ATEM does not answer on %s", addr)
		}
		if n < 12 {
			continue
		}
		b := buf[:n]
		length := int(binary.BigEndian.Uint16(b) & 0x07ff)
		if length < 12 || length > n {
			continue
		}
		answered = true
		cmd, session, packet := b[0]>>3, binary.BigEndian.Uint16(b[2:]), binary.BigEndian.Uint16(b[10:])
		if cmd&atemHello != 0 {
			if length > 12 && b[12] == 3 {
				return errors.New("the ATEM has no free connection, close another program that uses it")
			}
			a := atemHeader(atemAck, 12, session, 0)
			a[9] = 0x03
			c.Write(a)
			continue
		}
		if cmd&atemAckRequest != 0 {
			take, confirm := order.next(packet)
			if confirm {
				c.Write(atemHeader(atemAck, 12, session, order.last))
			}
			if take {
				gap = time.Time{}
			} else {
				if !confirm && gap.IsZero() {
					gap = time.Now()
				}
				continue
			}
		}
		if st.parse(b[12:length]) {
			tell(true, "ATEM connected", maps.Clone(st.in))
		}
	}
}

// atemOrder: confirming a packet confirms all before it as well. So one after a gap is neither taken nor confirmed, then
// the ATEM sends the lost one again; else a lost tally would stay wrong until the next cut.
type atemOrder struct {
	last  uint16 // 15 bits
	begun bool
}

// next: take = this is the packet that comes now, confirm = we have everything up to last.
func (o *atemOrder) next(packet uint16) (take, confirm bool) {
	const ids = 1 << 15
	packet %= ids
	if ahead := (packet - o.last) % ids; !o.begun || ahead == 1 {
		o.last, o.begun = packet, true
		return true, true
	} else {
		return false, ahead == 0 || ahead > ids/2 // sent again although we have it: our answer was lost
	}
}

type atemState struct {
	in      inputTally
	byInput bool // the mixer sends TlIn, which knows every input also in keys, supersource and other M/E rows
}

// parse goes through the commands of one packet; true = the tally is in it.
func (s *atemState) parse(b []byte) bool {
	news := false
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint16(b))
		if n < 8 || n > len(b) {
			break
		}
		name, p := string(b[4:8]), b[8:n]
		b = b[n:]
		switch {
		case name == "TlIn" && len(p) >= 2:
			count := int(binary.BigEndian.Uint16(p))
			s.byInput, news = true, true
			clear(s.in)
			for i := 1; i <= count && 1+i < len(p); i++ {
				if v := p[1+i] & 3; v != 0 {
					s.in[i] = v // bit 0 program, bit 1 preview, as here
				}
			}
		case (name == "PrgI" || name == "PrvI") && len(p) >= 4 && p[0] == 0 && !s.byInput:
			bit := byte(onProgram)
			if name == "PrvI" {
				bit = onPreview
			}
			for i, v := range s.in {
				if v &^= bit; v == 0 {
					delete(s.in, i)
				} else {
					s.in[i] = v
				}
			}
			if i := int(binary.BigEndian.Uint16(p[2:])); i >= 1 && i <= maxInput {
				s.in[i] |= bit
			}
			news = true
		}
	}
	return news
}

// ---- TSL UMD 5.0 over UDP ----

func tslSession(ctx context.Context, port, first int, tell report) error {
	pc, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("UDP %d could not be opened, another program uses it", port)
	}
	defer pc.Close()
	defer context.AfterFunc(ctx, func() { pc.Close() })()
	tell(false, fmt.Sprintf("waiting for TSL 5.0 on UDP %d", port), nil)
	in := inputTally{}
	buf := make([]byte, 4096)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			continue // Windows reports unreachable receivers here; that is no end
		}
		if parseTSL5(buf[:n], first, in) {
			// Many devices only send changes, so silence says nothing about the mixer.
			host, _, _ := net.SplitHostPort(from.String())
			tell(true, "TSL from "+host, maps.Clone(in))
		}
	}
}

// parseTSL5 takes the displays of one packet over into in; first = display number of input 1.
//
//	PBC u16 (bytes after it) | version u8 | flags u8 | screen u16 | displays: index u16, control u16, length u16, text
//
// all little-endian. control: bits 0-1 right lamp, 2-3 text, 4-5 left lamp (0 off, 1 red, 2 green, 3 amber).
func parseTSL5(b []byte, first int, in inputTally) bool {
	found := false
	le := binary.LittleEndian
	for len(b) >= 6 {
		if b[0] == 0xFE && b[1] == 0x02 { // wrapped as for TCP
			b = b[2:]
			continue
		}
		total := int(le.Uint16(b)) + 2
		if total < 6 || total > len(b) {
			break
		}
		flags, d := b[3], b[6:total]
		b = b[total:]
		if flags&2 != 0 {
			continue // screen control data, no displays
		}
		for len(d) >= 4 {
			index, control := int(le.Uint16(d)), le.Uint16(d[2:])
			if control&0x8000 != 0 {
				break // control data, not defined in 5.0
			}
			text := 0
			if len(d) >= 6 {
				text = int(le.Uint16(d[4:]))
			}
			var v byte
			for shift := 0; shift <= 4; shift += 2 {
				c := byte(control>>shift) & 3 // red = program, green = preview, amber = both
				v |= c
			}
			if i := index - first + 1; i >= 1 && i <= maxInput {
				found = true
				if v == 0 {
					delete(in, i)
				} else {
					in[i] = v
				}
			}
			d = d[min(len(d), 6+text):]
		}
	}
	return found
}

// ---- HTTP commands, the same as CameraTally TX: /api/tally?pgm=1&prv=2 ----

// httpTally takes the commands; who may send them is decided in remote.go.
type httpTally struct {
	news func()
	mu   sync.Mutex
	in   inputTally // here the numbers are cameras, not inputs
}

func (h *httpTally) inputs() inputTally {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.in)
}

// cameraList reads "all" or "1,3".
func cameraList(s string) ([]int, error) {
	var out []int
	if strings.EqualFold(strings.TrimSpace(s), "all") {
		for i := 1; i <= 16; i++ {
			out = append(out, i)
		}
		return out, nil
	}
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 1 || n > 16 {
			return nil, errors.New("cameras are all, or numbers from 1 to 16 with commas")
		}
		out = append(out, n)
	}
	return out, nil
}

func (h *httpTally) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// The order of CameraTally: off, then preview, then program.
	want := []struct {
		param string
		state byte
	}{{"off", 0}, {"prv", onPreview}, {"pgm", onProgram}}
	type change struct {
		cams  []int
		state byte
	}
	var changes []change
	if q.Has("clear") {
		all, _ := cameraList("all")
		changes = append(changes, change{all, 0})
	}
	for _, x := range want {
		if !q.Has(x.param) {
			continue
		}
		cams, err := cameraList(q.Get(x.param))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		changes = append(changes, change{cams, x.state})
	}
	if q.Has("cam") {
		cams, err := cameraList(q.Get("cam"))
		state, known := map[string]byte{"program": onProgram, "pgm": onProgram, "red": onProgram, "preview": onPreview, "prv": onPreview,
			"green": onPreview, "off": 0, "clear": 0}[strings.ToLower(q.Get("state"))]
		if err != nil || !known {
			http.Error(w, "use cam=1&state=program, preview or off", http.StatusBadRequest)
			return
		}
		changes = append(changes, change{cams, state})
	}
	if len(changes) == 0 {
		http.Error(w, "use pgm=1, prv=2, off=all or cam=1&state=program", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	for _, c := range changes {
		for _, n := range c.cams {
			if c.state == 0 {
				delete(h.in, n)
			} else {
				h.in[n] = c.state
			}
		}
	}
	h.mu.Unlock()
	h.news()
	writeJSON(w, map[string]bool{"ok": true})
}
