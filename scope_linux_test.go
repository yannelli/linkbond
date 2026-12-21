package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRouterClientScope(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte("#!/bin/sh\nprintf '%s\\n' \"$LB_CONFIG\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const list = "linkbond.main.clients='192.168.8.10' '192.168.8.64/26'"
	for config, want := range map[string]string{
		"":                                    "",
		"linkbond.main.client=''":             "",
		"linkbond.main.client='192.168.8.10'": "192.168.8.10",
		list + "\nlinkbond.main.client='192.168.8.10 192.168.8.64/26'": "192.168.8.10 192.168.8.64/26",
		"linkbond.main.client='192.168.8.10 192.168.8.64/26'\n" + list: "192.168.8.10 192.168.8.64/26",
		// An older package cleared or replaced the copy in client after the list was saved.
		list: "",
		list + "\nlinkbond.main.client='192.168.8.20'": "192.168.8.20",
	} {
		t.Setenv("LB_CONFIG", "linkbond.main.enabled='0'\n"+config)
		s, err := readSettings(false)
		if err != nil || strings.Join(s.clients, " ") != want {
			t.Errorf("%q: got %q, %v, want %q", config, s.clients, err, want)
		}
	}
	var most []string
	for i := range maxClients {
		most = append(most, fmt.Sprintf("10.0.%d.0/24", i))
	}
	if got, err := parseClients(most); err != nil || !slices.Equal(got, most) {
		t.Fatalf("maximum list: %v", err)
	}
	for _, entries := range [][]string{
		append(most, "10.1.0.0/24"), {"192.168.8.010"}, {"192.168.8.256"}, {"192.168.8.10/32"}, {"192.168.8.65/26"},
		{"0.0.0.0/0"}, {"192.168.8.0/024"}, {"::ffff:192.168.8.10"}, {"fd00::/64"}, {"192.168.8.10", "192.168.8.10"},
		{"192.168.8.0/25", "192.168.8.10"}, {"192.168.8.10;"}, {"192.168.8.0/24/1"},
	} {
		if _, err := parseClients(entries); err == nil {
			t.Errorf("accepted %q", entries)
		}
	}
	t.Setenv("LB_CONFIG", "linkbond.main.client='192.168.8.10 192.168.8.10'")
	if _, err := readSettings(false); err == nil {
		t.Error("accepted a repeated device")
	}
}
