package main

import (
	"context"
	"os"
	"testing"
)

func TestPublicIPv4(t *testing.T) {
	for ip, want := range map[string]bool{"31.164.141.224": true, "192.168.1.113": false, "100.64.1.2": false, "10.0.0.1": false, "8.8.8.8": true, "": false, "fe80::1": false} {
		if publicIPv4(ip) != want {
			t.Errorf("%q: want %v", ip, want)
		}
	}
}

// Asks the internet; only with FV_NET=1, since it needs a connection.
func TestDetectPublicIP(t *testing.T) {
	if os.Getenv("FV_NET") == "" {
		t.Skip("FV_NET not set")
	}
	r, err := detectPublicIP(context.Background())
	t.Logf("%+v %v", r, err)
	if err != nil {
		t.Fatal(err)
	}
}
