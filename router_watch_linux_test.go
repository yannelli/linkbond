package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRouterWatch(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	config, staged := filepath.Join(dir, "linkbond"), filepath.Join(dir, "autosocks")
	w := routerWatch{routes: fds[0], nft: fds[1], files: map[string][]byte{config: nil, staged: nil}}
	defer w.close()
	now := time.Now()
	if !w.changed(now) || w.changed(now.Add(2*time.Second)) {
		t.Fatal("expected an initial check then an idle tick")
	}
	for _, fd := range fds {
		for range 8 {
			if _, err := syscall.Write(fd, []byte("change")); err != nil {
				t.Fatal(err)
			}
		}
		if !w.changed(now) || w.changed(now) {
			t.Fatal("expected a single check for a burst of changes")
		}
	}
	for _, value := range []string{"1", "0", "1"} {
		if err := os.WriteFile(config+".new", []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(config+".new", config); err != nil {
			t.Fatal(err)
		}
		if !w.changed(now) || w.changed(now) {
			t.Fatal("missed atomic UCI replacement or repeated change")
		}
	}
	if err := os.WriteFile(staged, []byte("enabled=1"), 0600); err != nil {
		t.Fatal(err)
	}
	if !w.changed(now) || w.changed(now) {
		t.Fatal("missed staged Auto SOCKS change")
	}
	if !w.changed(now.Add(30*time.Second)) || w.changed(now.Add(32*time.Second)) {
		t.Fatal("expected a periodic audit then an idle tick")
	}
	failed := routerWatch{routes: fds[0], nft: -1}
	if !failed.changed(now) || !failed.changed(now.Add(2*time.Second)) {
		t.Fatal("failed subscription did not fall back to polling")
	}
}

func TestRouterWANMapping(t *testing.T) {
	var w routerWatch
	status := filepath.Join(t.TempDir(), "status")
	for _, tc := range []struct {
		line    string
		changed bool
	}{
		{"wan eth0 2 up ping", true},
		{"wan eth0 2 up 42", false},
		{"secondwan eth0 2 up ping", true},
		{"", true},
	} {
		if err := os.WriteFile(status, []byte(tc.line), 0600); err != nil {
			t.Fatal(err)
		}
		if w.wanChanged(status) != tc.changed || w.wanErr != nil {
			t.Fatalf("WAN mapping %q: %v, %v", tc.line, w.wanNames, w.wanErr)
		}
	}
}

func TestRouterHealthBetweenChecks(t *testing.T) {
	// Use the mockable host route commands for both health transitions.
	changes := hostIPFixture(t)
	desired := settings{host: true, priorities: map[string]string{"wan": "primary", "secondwan": "never"}}
	links := []uplink{{Name: "wan", Device: "eth0"}, {Name: "secondwan", Device: "eth1"}}
	p := &path{uplink: links[0], isp: ispCache{name: "Example Fiber", next: time.Now().Add(time.Hour)}}
	s := session{b: newBond(nil, false), paths: map[string]*path{"eth0": p}}
	for _, tc := range []struct {
		online, transition bool
	}{{false, false}, {true, true}, {true, false}, {false, true}} {
		p.stats.online.Store(tc.online)
		r := report{Server: hostEndpoint}
		if err := s.update(context.Background(), links, desired, nil, &r, false); err != nil {
			t.Fatal(err)
		}
		if s.routed != tc.online || len(r.Paths) != 2 || r.Paths[0].Online != tc.online || r.Paths[1].Priority != "never" {
			t.Fatalf("online=%v, routed=%v, paths=%v", tc.online, s.routed, r.Paths)
		}
		if (r.Paths[0].ISP == "Example Fiber") != tc.online || r.Paths[1].ISP != "" {
			t.Fatalf("unexpected ISP labels: %v", r.Paths)
		}
		if got := changes(); (len(got) != 0) != tc.transition {
			t.Fatalf("transition=%v, commands=%v", tc.transition, got)
		}
		t.Setenv("LB_ROUTES", "default dev tunbond table 32080 proto 231 scope 253 src "+clientIP)
	}
}

func TestRouterVPNBetweenChecks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const wg = `#!/bin/sh
case "$*" in
    'show all listen-port') echo "wgclient1 $PORT" ;;
    'show wgclient1 fwmark') echo "$MARK" ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "wg"), []byte(wg), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\necho \"$*\" >> \"$PATH/log\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	v := routerVPN{wireguard: true, block: true}
	var policy vpnPolicy
	for _, tc := range []struct {
		port, mark      string
		online, refresh bool
		want            string
	}{
		{"41000", "off", true, true, vpnDefault},
		{"41000", "off", true, false, ""},
		{"41001", "off", true, false, "sport 41001"},
		{"41001", "0x8000", true, false, "fwmark 0x8000"},
		{"41001", "0x8000", false, false, vpnBlock4},
		{"41001", "0x8000", false, false, ""},
		{"41002", "0x8000", false, false, "sport 41002"},
		{"41002", "0x8000", true, false, vpnDefault},
		{"41002", "0x8000", true, true, vpnDefault},
	} {
		t.Setenv("PORT", tc.port)
		t.Setenv("MARK", tc.mark)
		log := filepath.Join(dir, "log")
		if err := os.WriteFile(log, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := policy.update(v, tc.online, tc.refresh); err != nil {
			t.Fatal(err)
		}
		out, err := os.ReadFile(log)
		if err != nil || (tc.want == "") != (len(out) == 0) || !strings.Contains(string(out), tc.want) {
			t.Fatalf("%+v: commands=%s, err=%v", tc, out, err)
		}
	}
}
