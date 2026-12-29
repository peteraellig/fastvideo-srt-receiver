// Package usbtally reads the digital inputs of an ETH box (FastVideo Tally) on USB. A part of the package of the same
// name in Z:\Projects\fastvideo_tally, which also writes the firmware; port_windows.go is the same there.
package usbtally

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Found is an ESP32 plugged in. Chip is the factory MAC, or begins with "M5-" for the adapter of an M5 device.
type Found struct {
	Port string `json:"port"`
	Chip string `json:"chip"`
}

var ErrBusy = errors.New("another program uses the device")

// Port is a serial port. Read returns 0, nil when nothing comes for a short time.
type Port interface {
	io.ReadWriteCloser
	Lines(dtr, rts bool) error
}

// Conn asks and gets answers line by line.
type Conn struct {
	Port
	rest []byte
}

// ErrSilent: the device is there but is no ETH box, or is still starting.
var ErrSilent = errors.New("the device does not answer")

// Inputs asks a box for the levels of its digital inputs, true = HIGH.
func (c *Conn) Inputs(wait time.Duration) (levels [8]bool, err error) {
	err = c.talk("DI", wait, func(text string) bool {
		t, ok := strings.CutPrefix(text, "FVB di levels=")
		if !ok || len(t) != len(levels) || strings.Trim(t, "01") != "" {
			return false
		}
		for i := range levels {
			levels[i] = t[i] == '1'
		}
		return true
	})
	return levels, err
}

func (c *Conn) talk(line string, wait time.Duration, take func(string) bool) error {
	c.rest = nil
	buf := make([]byte, 256)
	for i := 0; i < 20; i++ { // what is left from before
		if n, err := c.Read(buf); err != nil {
			return err
		} else if n < len(buf) {
			break
		}
	}
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		return err
	}
	for end := time.Now().Add(wait); time.Now().Before(end); {
		n, err := c.Read(buf)
		if err != nil {
			return err
		}
		c.rest = append(c.rest, buf[:n]...)
		for {
			at := bytes.IndexByte(c.rest, '\n')
			if at < 0 {
				break
			}
			text := strings.TrimSpace(string(c.rest[:at]))
			c.rest = c.rest[at+1:]
			if take(text) {
				return nil
			}
			if what, bad := strings.CutPrefix(text, "ERR "); bad {
				return fmt.Errorf("the device refused: %s", what)
			}
		}
		if len(c.rest) > 4096 {
			c.rest = nil
		}
	}
	return ErrSilent
}
