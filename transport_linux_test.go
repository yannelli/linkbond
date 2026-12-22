package main

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestRouterTransports(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte("#!/bin/sh\nprintf '%s\\n' \"$LB_CONFIG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const config = "linkbond.main.transport_bonded='speed'\nlinkbond.main.transport_balanced='latency'\nlinkbond.main.transport_redundant='tcp'\n"
	for mode, want := range map[string]string{"bonded": "speed", "balanced": "latency", "redundant": "tcp"} {
		t.Setenv("LB_CONFIG", config+"linkbond.main.mode='"+mode+"'")
		s, err := readSettings(false)
		if err != nil || s.transports[s.mode] != want {
			t.Fatalf("%s: %v, %v", mode, s.transports, err)
		}
	}
	t.Setenv("LB_CONFIG", "linkbond.main.transport_bonded='bogus'")
	if _, err := readSettings(false); err == nil {
		t.Fatal("accepted invalid transport")
	}
}

func TestHostTransports(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transport.json")
	if got, err := readTransports(file); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("missing file: transports = %v, error = %v", got, err)
	}
	if err := os.WriteFile(file, []byte(`{"balanced":"auto","redundant":"latency"}`), 0600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"balanced": "auto", "redundant": "latency"}
	if got, err := readTransports(file); err != nil || !maps.Equal(got, want) {
		t.Fatalf("transports = %v, error = %v", got, err)
	}
}

func TestInvalidHostTransports(t *testing.T) {
	file := filepath.Join(t.TempDir(), "transport.json")
	for _, raw := range []string{
		``, `null`, `[]`, `{`, `{} {}`, `{"":"auto"}`, `{"single":"tcp"}`, `{"Balanced":"speed"}`,
		`{"bonded":""}`, `{"bonded":null}`, `{"balanced":"tcp","redundant":false}`,
		`{"balanced":"udp"}`, `{"redundant":" TCP "}`, `{"bonded":null,"bonded":"speed"}`,
		`{"bonded":"speed","bonded":"tcp"}`,
	} {
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readTransports(file); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
