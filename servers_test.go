package main

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func TestServerPairings(t *testing.T) {
	dir := t.TempDir()
	write := func(path string, contents []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "peers"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"peer.pem", "peers/home.pem"} {
		d := t.TempDir()
		if err := generate(d); err != nil {
			t.Fatal(err)
		}
		pem, err := os.ReadFile(filepath.Join(d, "local.pem"))
		if err != nil {
			t.Fatal(err)
		}
		write(path, pem)
	}
	write("server", []byte("192.0.2.1\n"))
	legacy, err := loadServers(dir)
	if err != nil || len(legacy) != 1 || legacy["vps"].Address != "192.0.2.1" {
		t.Fatalf("legacy pairing: %v, %v", legacy, err)
	}
	write("servers.json", []byte(`{
		"home":{"label":"Home","address":"192.0.2.2"},
		"vps":{"label":"Override","address":"192.0.2.3"},
		"../peer":{"label":"Invalid","address":"192.0.2.4"},
		"missing":{"label":"No certificate","address":"192.0.2.5"}
	}`))
	servers, err := loadServers(dir)
	if err != nil || len(servers) != 2 || servers["home"].Label != "Home" || servers["vps"].Address != "192.0.2.1" {
		t.Fatalf("server profiles: %v, %v", servers, err)
	}
	for id, path := range map[string]string{"vps": "peer.pem", "home": "peers/home.pem"} {
		pem, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		want := x509.NewCertPool()
		if !want.AppendCertsFromPEM(pem) || !servers[id].config.RootCAs.Equal(want) {
			t.Fatalf("%s did not trust exactly its own server certificate", id)
		}
	}
}
