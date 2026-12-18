package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRouterPriorities(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(`#!/bin/sh
printf "%s\n" "linkbond.main.enabled='1'" "linkbond.main.mode='balanced'" "linkbond.main.priorities='secondwan:backup modem_1:auto wwan:auto tethering:never'"
`), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := readSettings(false)
	if err != nil || !s.enabled || s.mode != "balanced" {
		t.Fatalf("existing settings changed: %+v, %v", s, err)
	}
	for name, want := range map[string]string{"wan": "primary", "secondwan": "backup", "modem_1": "secondary", "wwan": "primary", "tethering": "never"} {
		if got := effectivePriority(name, priorityFor(s.priorities, name)); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	for _, raw := range []string{"wan", "wan:ignore", "wan:backup wan:primary", "bad/name:auto"} {
		if _, err := parsePriorities(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestInvalidHostPriorities(t *testing.T) {
	file := filepath.Join(t.TempDir(), "priorities.json")
	for _, raw := range []string{`null`, `[]`, `{"eth0":""}`, `{"eth1":"off"}`, `{"x y":"never"}`} {
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readPriorities(file); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
