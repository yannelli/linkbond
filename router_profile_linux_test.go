package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func profileFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "peers"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"peer.pem", "peers/home.pem", "peers/other.pem"} {
		peer := t.TempDir()
		if err := generate(peer); err != nil {
			t.Fatal(err)
		}
		writeProfileFile(t, dir, name, profileFile(t, peer, "local.pem"))
	}
	writeProfileFile(t, dir, "server", "192.0.2.1\n")
	writeProfileFile(t, dir, "servers.json", `{
		"home":{"label":"Home","address":"192.0.2.2","other":{"count":12345678901234567890}},
		"other":{"label":"Other","address":"192.0.2.3","note":true}
	}`)
	return dir
}

func profileFile(t *testing.T, dir, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeProfileFile(t *testing.T, dir, path, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, path), []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestRouterProfileReload(t *testing.T) {
	dir := profileFixture(t)
	identity := make(map[string]string)
	for _, name := range []string{"key.pem", "local.pem", "peer.pem", "peers/home.pem", "peers/other.pem"} {
		identity[name] = profileFile(t, dir, name)
	}
	before := profileFile(t, dir, "servers.json")
	if err := updateProfile(dir, profileEdit{Profile: "vps", Label: " Office ", Address: "192.0.2.10", OldLabel: "VPS"}); err != nil {
		t.Fatal(err)
	}
	if profileFile(t, dir, "servers.json") != before || profileFile(t, dir, "label") != "Office\n" || profileFile(t, dir, "server") != "192.0.2.10\n" {
		t.Fatal("incorrect legacy profile update")
	}
	if err := updateProfile(dir, profileEdit{Profile: "home", Label: "House", Address: "192.168.1.20"}); err != nil {
		t.Fatal(err)
	}
	servers, err := loadServers(dir)
	if err != nil || len(servers) != 3 || servers["vps"].Label != "Office" || servers["vps"].Address != "192.0.2.10" ||
		servers["home"].Label != "House" || servers["home"].Address != "192.168.1.20" || servers["other"].Address != "192.0.2.3" {
		t.Fatalf("reloaded servers: %v, %v", servers, err)
	}
	var raw map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(profileFile(t, dir, "servers.json")), &raw); err != nil {
		t.Fatal(err)
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(raw["home"]["other"], &metadata) != nil || string(metadata["count"]) != "12345678901234567890" || string(raw["other"]["note"]) != "true" {
		t.Fatal("lost existing profile fields")
	}
	for name, original := range identity {
		if profileFile(t, dir, name) != original {
			t.Fatalf("profile edit changed %s", name)
		}
	}
}

func TestRouterProfileRejectsInvalidEdits(t *testing.T) {
	dir := profileFixture(t)
	before := profileFile(t, dir, "servers.json")
	for _, req := range []profileEdit{
		{Profile: "missing", Label: "New", Address: "192.0.2.4"},
		{Profile: "../home", Label: "New", Address: "192.0.2.4"},
		{Profile: "home", Label: "Home", Address: "192.0.2.2"},
		{Profile: "vps", Label: "hOME", Address: "192.0.2.1"},
		{Profile: "home", Label: "New", Address: "192.0.2.1"},
		{Profile: "home", Label: "New", Address: "192.0.2.4", OldLabel: "Before"},
		{Profile: "home", Label: "New", Address: "192.0.2.4", OldAddress: "192.0.2.5"},
		{Profile: "vps", Label: "-name", Address: "192.0.2.4"},
		{Profile: "home", Label: "", Address: "192.0.2.4"},
	} {
		if err := updateProfile(dir, req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	for _, address := range []string{"", "::1", "::ffff:192.0.2.7", "0.1.2.3", "127.0.0.1", "169.254.1.1", "224.0.0.1", "240.0.0.1", "192.0.2.04", "192.0.2.4/32"} {
		if err := updateProfile(dir, profileEdit{Profile: "vps", Label: "New", Address: address}); err == nil {
			t.Fatalf("accepted %q", address)
		}
	}
	if profileFile(t, dir, "servers.json") != before || profileFile(t, dir, "server") != "192.0.2.1\n" || exists(filepath.Join(dir, "label")) {
		t.Fatal("invalid edit changed a profile")
	}
}

func TestRouterProfilePreservesDamagedFiles(t *testing.T) {
	dir := profileFixture(t)
	for _, damaged := range []string{`{`, `null`, `{"home":null}`, `{"missing":{"label":"Lost","address":"192.0.2.3"}}`,
		`{"home":{},"home":{"label":"Home","address":"192.0.2.2"}}`,
		`{"home":{"label":"Duplicate","label":"Home","address":"192.0.2.2"}}`} {
		writeProfileFile(t, dir, "servers.json", damaged)
		if err := updateProfile(dir, profileEdit{Profile: "home", Label: "New", Address: "192.0.2.4"}); err == nil || profileFile(t, dir, "servers.json") != damaged {
			t.Fatalf("did not preserve %q", damaged)
		}
	}
	writeProfileFile(t, dir, "servers.json", `{}`)
	writeProfileFile(t, dir, "label", "damaged\nlabel")
	if err := updateProfile(dir, profileEdit{Profile: "vps", Label: "New", Address: "192.0.2.4"}); err == nil || profileFile(t, dir, "label") != "damaged\nlabel" || profileFile(t, dir, "server") != "192.0.2.1\n" {
		t.Fatal("overwrote damaged legacy profile")
	}
}
