package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupMode(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"\n", "balanced"}, {"0\n2\n", "bonded"}, {"3\n", "redundant"},
	} {
		var screen bytes.Buffer
		w := wizard{in: bufio.NewScanner(strings.NewReader(tc.input)), out: &screen}
		if got, err := w.mode(); err != nil || got != tc.want {
			t.Fatalf("mode = %q, error = %v: %s", got, err, screen.String())
		}
	}
}

func TestSetupPriority(t *testing.T) {
	file := filepath.Join(t.TempDir(), "priorities.json")
	choose := func(links []uplink, input string, want map[string]string) string {
		t.Helper()
		var screen bytes.Buffer
		w := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: &screen}
		if err := w.setPriority(file, links); err != nil {
			t.Fatal(err)
		}
		if got, err := readPriorities(file); err != nil || !maps.Equal(got, want) {
			t.Fatalf("priorities = %v, error = %v: %s", got, err, screen.String())
		}
		return strings.Join(strings.Fields(screen.String()), " ")
	}
	choose([]uplink{{Name: "wwan0"}}, "1\n2\n", map[string]string{"wwan0": "auto"})
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("priority file = %v, error = %v", info, err)
	}
	both := map[string]string{"eth0": "backup", "wwan0": "auto"}
	screen := choose([]uplink{{Name: "eth0"}}, "1\n4\n", both)
	if !strings.Contains(screen, "eth0 primary") || !strings.Contains(screen, "wwan0 automatic (secondary) · not detected") {
		t.Fatalf("missing default or saved priority: %s", screen)
	}
	choose(nil, "1\n\n", both)
	choose(nil, "2\n1\n", map[string]string{"eth0": "backup"})
}

func TestSetupPriorityQuit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "priorities.json")
	for _, input := range []string{"q\n", "1\nq\n"} {
		w := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: &bytes.Buffer{}}
		if err := w.setPriority(file, []uplink{{Name: "eth0"}}); !errors.Is(err, context.Canceled) || exists(file) {
			t.Fatalf("did not cancel on %q: %v", input, err)
		}
	}
}

func TestSetupTransport(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transport.json")
	choose := func(input string, want map[string]string) string {
		t.Helper()
		var screen bytes.Buffer
		w := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: &screen}
		if err := w.setTransport(file); err != nil {
			t.Fatal(err)
		}
		if got, err := readTransports(file); err != nil || !maps.Equal(got, want) {
			t.Fatalf("transports = %v, error = %v: %s", got, err, screen.String())
		}
		return strings.Join(strings.Fields(screen.String()), " ")
	}
	choose("\n\n", nil)
	if exists(file) {
		t.Fatal("accepting the default wrote a file")
	}
	choose("1\n2\n", map[string]string{"balanced": "tcp"})
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("transport file = %v, error = %v", info, err)
	}
	both := map[string]string{"balanced": "tcp", "bonded": "speed"}
	choose("2\n3\n", both)
	all := map[string]string{"balanced": "tcp", "bonded": "speed", "redundant": "latency"}
	screen := choose("3\n4\n", all)
	if !strings.Contains(screen, "balanced tcp") || !strings.Contains(screen, "bonded speed") || !strings.Contains(screen, "redundant auto") {
		t.Fatalf("missing default or saved transport: %s", screen)
	}
	choose("2\n\n", all)
	choose("3\n1\n", both)
}

func TestSetupTransportQuit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transport.json")
	for _, input := range []string{"q\n", "1\nq\n"} {
		w := wizard{in: bufio.NewScanner(strings.NewReader(input)), out: &bytes.Buffer{}}
		if err := w.setTransport(file); !errors.Is(err, context.Canceled) || exists(file) {
			t.Fatalf("did not cancel on %q: %v", input, err)
		}
	}
}

func TestSetupPathStatus(t *testing.T) {
	for _, tc := range []struct {
		path pathReport
		want string
	}{
		{pathReport{Online: true, RTT: 12, MOS: 4}, "primary · 12.0 ms · quality 4.00/4.5"},
		{pathReport{Priority: "auto", EffectivePriority: "secondary", ISP: "Example Mobile", Online: true, Standby: true, RTT: 32, MOS: 4},
			"automatic (secondary) · Example Mobile · standby · 32.0 ms · quality 4.00/4.5"},
		{pathReport{Online: true, UDP: true, TransportPolicy: "speed"}, "primary · UDP (speed) · 0.0 ms · quality 0.00/4.5"},
		{pathReport{Online: true, TransportPolicy: "latency"}, "primary · TCP fallback · 0.0 ms · quality 0.00/4.5"},
		{pathReport{Priority: "never"}, "never · excluded"},
		{pathReport{Priority: "backup", Error: "Update the server."}, "backup · offline · Update the server."},
	} {
		if got := tc.path.status(); got != tc.want {
			t.Fatalf("status = %q, want %q", got, tc.want)
		}
	}
}

func TestSetupNeedsConsent(t *testing.T) {
	for _, text := range []string{"", "\n", "no\n", "q\n"} {
		w := wizard{in: bufio.NewScanner(strings.NewReader(text)), out: &bytes.Buffer{}}
		err := w.confirm("Install?")
		if err == nil || (text != "" && !errors.Is(err, context.Canceled)) {
			t.Fatalf("did not cancel on %q: %v", text, err)
		}
	}
}
