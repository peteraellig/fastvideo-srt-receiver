// Package wire is what the tally bridge, the control room program and the board say to each other. All call the bridge
// by WebSocket with the access key of the bridge ("Authorization: Bearer ...").
//
// Board, GET /tally with its code in "X-Tally-Code":
//
//	bridge -> board  'T' | version 1 | flags (bit 0: the mixer is there, bit 1: outputs 5-8 are preview) | sequence u32 | count | one state per camera
//	                 'K' nothing new, the bridge is alive
//	board -> bridge  'E' | sequence u32, when the tally has been applied
//	                 'K' as the answer to 'K'
//	                 'D' | count | per tally display: chip[6], camera, battery (percent, 255 = none); which ones are there
//
// Control room, GET /control:
//
//	control -> bridge  text, Hello: which boards it wants; again whenever that changes
//	                   'T' ... as above, at every change and each second, always the whole state
//	bridge -> control  text, Status: how its boards are, at every change
//	                   'E' | sequence u32 | code of the board
//	                   'K'
//
// Phones, for everybody and without the key: GET /<number> is the page, GET /phone/<number> its tally (bridge/phone.go).
// The number (8 characters, up to 0.1.14 six digits) belongs to a control room, is in its Hello and only lets one look.
// Everybody can take the access key out of the program, so the bridge keeps a number for its control room, see bridge/phone.go.
//
// The code of a board is its room and its secret at once: whoever knows it may feed the board. The first control room
// that asks for it has it, the others are told "taken". The bridge never makes up a tally: when the control room is
// gone, the board notices the missing 'T' and switches off by itself after 3 s.
package wire

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

const (
	Cameras   = 16
	MaxBoards = 16 // of one control room

	MaxDisplays = 24 // of one board

	Off     = 0
	Preview = 1
	Program = 2

	Repeat  = time.Second             // the control room repeats the tally, the bridge says 'K'
	Silence = 2500 * time.Millisecond // nothing came from the bridge for this long: connect anew
)

type Hello struct {
	ID    string   `json:"id"` // of this program run: its new connection replaces the old one, which may still hang
	Codes []string `json:"codes"`
	Watch string   `json:"watch"`           // the number for phones, "" = none
	Names []string `json:"names"`           // of the cameras, for the phones
	Owner string   `json:"owner,omitempty"` // secret of this installation: the bridge gives it its number back after a break
}

type Status struct {
	Boards  []Board `json:"boards"`
	Watch   string  `json:"watch"`   // of the number for phones: "online", "taken", "" = none
	Viewers int     `json:"viewers"` // phones that look now
}

type Board struct {
	Code   string `json:"code"`
	State  string `json:"state"` // "online", "offline", "taken"
	Since  int64  `json:"since"` // unix time, only online
	Detail string `json:"detail"`
	// The tally displays that say they are there. nil: the board does not tell (older firmware, or just started).
	Displays []Display `json:"displays"`
}

type Display struct {
	Chip    string `json:"chip"`
	Camera  int    `json:"camera"`
	Battery int    `json:"battery"` // percent, -1 = none
}

const displayBytes = 8

// DecodeDisplays reads 'D'; sorted by nothing, as the board has them.
func DecodeDisplays(f []byte) ([]Display, bool) {
	if len(f) < 2 || f[0] != 'D' || f[1] > MaxDisplays || len(f) != 2+displayBytes*int(f[1]) {
		return nil, false
	}
	list := []Display{}
	for p := f[2:]; len(p) > 0; p = p[displayBytes:] {
		d := Display{Chip: strings.ToUpper(hex.EncodeToString(p[:6])), Camera: int(p[6]), Battery: int(p[7])}
		if d.Camera < 1 || d.Camera > Cameras {
			return nil, false
		}
		if d.Battery > 100 {
			d.Battery = -1
		}
		list = append(list, d)
	}
	return list, true
}

func EncodeTally(seq uint32, valid bool, states [Cameras]byte) []byte {
	f := make([]byte, 8, 8+Cameras)
	f[0], f[1], f[7] = 'T', 1, Cameras
	if valid {
		f[2] = 1
	}
	binary.BigEndian.PutUint32(f[3:], seq)
	return append(f, states[:]...)
}

// SplitOutputs: outputs 1-4 of the board are program and 5-8 preview of camera 1-4, instead of program of camera 1-8.
func SplitOutputs(tally []byte) { tally[2] |= 2 }

func DecodeTally(f []byte) (seq uint32, valid bool, states [Cameras]byte, ok bool) {
	if len(f) != 8+Cameras || f[0] != 'T' || f[1] != 1 || f[2] > 3 || f[7] != Cameras {
		return
	}
	for i, s := range f[8:] {
		if s > Program {
			return
		}
		states[i] = s
	}
	return binary.BigEndian.Uint32(f[3:]), f[2]&1 != 0, states, true
}

// ---- codes: 12 characters without those that look alike (I, O, 0, 1), 60 bits

const letters = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func NewCode() string {
	b := make([]byte, 12)
	rand.Read(b)
	for i := range b {
		b[i] = letters[b[i]&31]
	}
	return string(b)
}

// NewNumber is for phones: two groups of four, easy to type and 40 bits.
func NewNumber() string { return NewCode()[:8] }

// ParseNumber also takes the six digits of programs up to 0.1.14.
func ParseNumber(s string) (string, bool) {
	s = strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(strings.TrimSpace(s)))
	return s, len(s) == 6 && strings.Trim(s, "0123456789") == "" || len(s) == 8 && strings.Trim(s, letters) == ""
}

// ParseCode takes what somebody typed: small letters, dashes and spaces do not matter.
func ParseCode(s string) (string, bool) {
	s = strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(strings.TrimSpace(s)))
	if len(s) != 12 || strings.Trim(s, letters) != "" {
		return "", false
	}
	return s, true
}

func ShowCode(c string) string {
	if len(c) != 12 {
		return c
	}
	return c[:4] + "-" + c[4:8] + "-" + c[8:]
}

// ---- link: fvtally://host:port/?key=<access key>[&fp=<SHA-256 of the certificate>]

type Link struct {
	Host string // host:port
	Key  string
	FP   []byte // nil: the certificate must come from a public authority
}

func ParseLink(s string) (Link, error) {
	bad := errors.New("this is not a complete link of a tally bridge (fvtally://...)")
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "fvtally" || u.Hostname() == "" || len(u.Query().Get("key")) < 16 {
		return Link{}, bad
	}
	l := Link{Host: u.Host, Key: u.Query().Get("key")}
	if u.Port() == "" {
		l.Host = net.JoinHostPort(u.Hostname(), "443")
	}
	if fp := u.Query().Get("fp"); fp != "" {
		if l.FP, err = hex.DecodeString(fp); err != nil || len(l.FP) != 32 {
			return Link{}, bad
		}
	}
	return l, nil
}
