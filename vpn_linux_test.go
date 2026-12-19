package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRouterVPNSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte("#!/bin/sh\nprintf '%s\\n' \"$LB_CONFIG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const cfg = "linkbond.main.enabled='1'\nlinkbond.main.mode='balanced'\n"
	t.Setenv("LB_CONFIG", cfg)
	s, err := readSettings(false)
	if err != nil || s.vpn.selected() || s.vpn.block || s.vpn.pauseReason("wgclient2") == "" {
		t.Fatalf("legacy settings: %+v, %v", s, err)
	}
	t.Setenv("LB_CONFIG", cfg+"linkbond.main.tailscale='1'\nlinkbond.main.wireguard='1'\nlinkbond.main.vpn_fallback='block'")
	s, err = readSettings(false)
	if err != nil || !s.vpn.tailscale || !s.vpn.wireguard || !s.vpn.block || s.vpn.pauseReason("wgclient2") != "" || s.vpn.pauseReason("ovpnclient1") == "" {
		t.Fatalf("opted in: %+v, %v", s, err)
	}
	t.Setenv("LB_CONFIG", cfg+"linkbond.main.vpn_fallback='unknown'")
	if _, err = readSettings(false); err == nil {
		t.Fatal("invalid fallback accepted")
	}
}

func TestVPNSelectors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const wg = `#!/bin/sh
case "$*" in
    'show all listen-port') printf 'wgserver\t51820\nwgclient1\t41000\nwgclient2\t50000\nwgclient3\t0\n' ;;
    'show wgclient1 fwmark') echo 0x8000 ;;
    'show wgclient2 fwmark') echo off ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "wg"), []byte(wg), 0700); err != nil {
		t.Fatal(err)
	}
	ports := []string{"fwmark 0x8000 iif lo ipproto udp sport 41000", "iif lo ipproto udp sport 50000"}
	for _, tc := range []struct {
		vpn  routerVPN
		want []string
	}{
		{routerVPN{}, nil},
		{routerVPN{tailscale: true}, []string{tailscaleSelector}},
		{routerVPN{wireguard: true}, ports},
		{routerVPN{wireguard: true, tailscale: true}, append([]string{tailscaleSelector}, ports...)},
	} {
		if got, err := tc.vpn.selectors(); err != nil || !slices.Equal(got, tc.want) {
			t.Fatalf("selectors %v, %v; want %v", got, err, tc.want)
		}
	}
}

func TestVPNRouting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const ip = `#!/bin/sh
case "$*" in
    '-4 -N -o rule show') echo "$RULES4" ;;
    '-6 -N -o rule show') echo "$RULES6" ;;
    '-4 -N -o route show table all') echo "$ROUTES4" ;;
    '-6 -N -o route show table all') echo "$ROUTES6" ;;
    *) echo "$*" >> "$PATH/changes" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(ip), 0700); err != nil {
		t.Fatal(err)
	}
	changes := func(v routerVPN, up bool) string {
		t.Helper()
		path := filepath.Join(dir, "changes")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := v.sync(up); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	v := routerVPN{tailscale: true, block: true}
	const rule = "pref 110 fwmark 0x80000/0xff0000 iif lo lookup 32082 proto 231"
	initial := changes(v, false)
	for _, want := range []string{"-4 route add " + vpnBlock4, "-6 route add " + vpnBlock6, "-4 rule add " + rule, "-6 rule add " + rule, "throw 100.64.0.0/10", "throw 192.168.0.0/16"} {
		if !strings.Contains(initial, want) {
			t.Fatalf("missing %q in %s", want, initial)
		}
	}
	if strings.Contains(initial, "dev tunbond") || strings.Index(initial, vpnBlock4) > strings.Index(initial, "-4 rule add") {
		t.Fatalf("unsafe guard activation: %s", initial)
	}
	const installed = "110: from all fwmark 0x80000/0xff0000 iif lo lookup 32082 proto 231"
	t.Setenv("RULES4", "5210: from all fwmark 0x80000/0xff0000 lookup 254\n"+installed)
	t.Setenv("RULES6", installed)
	t.Setenv("ROUTES6", "7 2000::/3 dev lo table 32082 proto 231 metric 32760 pref medium")
	routes := "7 default table 32082 proto 231 metric 32760\n"
	for _, dst := range bypassIPv4 {
		routes += "9 " + dst + " table 32082 proto 231\n"
	}
	t.Setenv("ROUTES4", routes)
	if got := changes(v, true); got != "-4 route add "+vpnDefault+"\n" {
		t.Fatalf("recovery: %s", got)
	}
	t.Setenv("ROUTES4", routes+"default dev tunbond table 32082 proto 231 scope 253 src 172.31.254.250")
	if got := changes(v, true); got != "" {
		t.Fatalf("healthy policy changed: %s", got)
	}
	if got := changes(v, false); got != "-4 route del "+vpnDefault+"\n" {
		t.Fatalf("guard removed during outage: %s", got)
	}
	v.block = false
	if got := changes(v, false); !strings.HasPrefix(got, "-4 rule del "+rule) || !strings.Contains(got, "-6 rule del "+rule) || strings.Contains(got, "5210") {
		t.Fatalf("fallback: %s", got)
	}
	t.Setenv("RULES4", "110: from all fwmark 0x8000 iif lo ipproto ipproto-17 sport 41500 lookup 32082 proto 231")
	if got := changes(routerVPN{}, false); !strings.Contains(got, "-4 rule del pref 110 fwmark 0x8000 iif lo ipproto udp sport 41500 lookup 32082 proto 231") {
		t.Fatalf("stale WireGuard rule: %s", got)
	}
	for _, conflict := range []string{"110: from all lookup 254", "123: from all lookup 32082", "110: from all fwmark 0x8000 iif lo lookup 32082 proto 231"} {
		t.Setenv("RULES4", conflict)
		if err := syncVPNFamily("-4", nil, []string{tailscaleSelector}); err == nil {
			t.Fatalf("accepted foreign policy: %s", conflict)
		}
	}
}
