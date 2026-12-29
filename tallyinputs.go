package main

// Digital inputs as mixer: an ETH box of FastVideo Tally on USB in the control room takes the tally contacts of a mixer
// that speaks no protocol. Inputs 1-4 are program of camera 1-4, inputs 5-8 preview. The box needs no network for this;
// its firmware comes from FastVideo Tally ("Set up devices"). Taken over from digital.go there, but the box is found
// by itself: the one on USB that answers.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"fastvideoreceiver/usbtally"
)

const (
	contactsEvery = 15 * time.Millisecond
	contactsTries = 3 // so often a device that does not answer is asked, until it is plugged in anew
)

type contacts struct {
	silent map[string]int // chip -> how often it did not answer
	// replaced by the tests
	list func() ([]usbtally.Found, error)
	dial func(port string) (usbtally.Port, error)
}

func newContacts() *contacts {
	return &contacts{silent: map[string]int{}, list: usbtally.List, dial: usbtally.Open}
}

func (c *contacts) session(ctx context.Context, active string, tell report) error {
	found, err := c.list()
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, f := range found {
		there[f.Chip] = true
	}
	for chip := range c.silent {
		if !there[chip] {
			delete(c.silent, chip)
		}
	}
	trouble := errors.New("no ETH box on USB, its digital inputs take the contacts of the mixer")
	for _, f := range found {
		if strings.HasPrefix(f.Chip, "M5-") || c.silent[f.Chip] >= contactsTries {
			continue
		}
		p, err := c.dial(f.Port)
		if err != nil {
			trouble = fmt.Errorf("the ETH box on USB cannot be read: %w", err)
			continue
		}
		answered, err := readContacts(ctx, usbtally.Conn{Port: p}, active, tell)
		if answered || ctx.Err() != nil {
			return err
		}
		c.silent[f.Chip]++
	}
	return trouble
}

// readContacts reads until the box is gone; answered = it is one.
func readContacts(ctx context.Context, conn usbtally.Conn, active string, tell report) (answered bool, err error) {
	defer conn.Close()
	last := ""
	for quiet := 0; ctx.Err() == nil; {
		levels, err := conn.Inputs(300 * time.Millisecond)
		if errors.Is(err, usbtally.ErrSilent) && quiet < 2 {
			quiet++
			continue
		}
		if err != nil {
			return answered, errors.New("the ETH box with the digital inputs is gone")
		}
		quiet, answered = 0, true
		in, on := inputTally{}, []string{}
		for i, high := range levels {
			if high != (active == "high") {
				continue
			}
			on = append(on, fmt.Sprint(i+1))
			if i < cameras {
				in[i+1] |= onProgram
			} else {
				in[i+1-cameras] |= onPreview
			}
		}
		text := "digital inputs, none is active"
		if len(on) > 0 {
			text = "digital inputs, active: " + strings.Join(on, ", ")
		}
		if text != last {
			last = text
			tell(true, text, in)
		}
		select {
		case <-ctx.Done():
		case <-time.After(contactsEvery):
		}
	}
	return answered, ctx.Err()
}
