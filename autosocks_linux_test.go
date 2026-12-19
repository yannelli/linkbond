package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAutoSocksSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const ip = `#!/bin/sh
case "$*" in
  '-j -4 route get 1.1.1.1') echo '[{"dev":"eth0","gateway":"192.0.2.1"}]' ;;
  '-j -4 route get 1.1.1.1 mark 0x80000') echo '[{"dev":"usb0","gateway":"198.51.100.5"}]' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(ip), 0700); err != nil {
		t.Fatal(err)
	}
	wired := uplink{Name: "wan", Device: "eth0", Gateway: "192.0.2.1"}
	phone := uplink{Name: "tethering", Device: "usb0", Gateway: "198.51.100.1"}
	for _, tc := range []struct {
		mode        string
		host        string
		force       bool
		wan, tether string
	}{
		{"", "", false, "", ""},
		{"", "", true, "", "198.51.100.1:8228"},
		{"both", "", false, "", "198.51.100.5:8228"},
		{"tailscale", "198.51.100.3", false, "", "198.51.100.3:8228"},
		{"wireguard", "", false, "192.0.2.1:8228", ""},
		{"tcp", "", true, "192.0.2.1:8228", "198.51.100.1:8228"},
	} {
		a := autoSocks{enabled: tc.mode != "", port: "8228", host: tc.host, mode: tc.mode, links: map[string]bool{"tethering": tc.force}}
		selected, err := a.route(false)
		if err != nil || a.endpoint(wired, selected) != tc.wan || a.endpoint(phone, selected) != tc.tether {
			t.Fatalf("%+v: route %+v, got %q and %q: %v", tc, selected, a.endpoint(wired, selected), a.endpoint(phone, selected), err)
		}
	}
	a := autoSocks{enabled: true, mode: "both"}
	if _, err := a.route(true); err == nil {
		t.Fatal("accepted a recursive Tailscale route")
	}
}

func TestMissingAutoSocksConfiguration(t *testing.T) {
	wan := uplink{Name: "wan", Device: "lo", Source: "192.0.2.2"}
	a := autoSocks{links: map[string]bool{"wan": true}}
	wan.Proxy = a.endpoint(wan, uplink{})
	if wan.Proxy == "" {
		t.Fatal("missing proxy allowed direct dialing")
	}
	if conn, err := dialWAN(context.Background(), wan, "192.0.2.1:443", true); err == nil {
		conn.Close()
		t.Fatal("missing Auto SOCKS endpoint succeeded")
	}
}
