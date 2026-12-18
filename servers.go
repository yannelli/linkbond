package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const defaultProfile = "vps"

var profileID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

type serverProfile struct {
	Label   string `json:"label"`
	Address string `json:"address"`
	config  *tls.Config
}

func loadServers(dir string) (map[string]serverProfile, error) {
	address, err := os.ReadFile(filepath.Join(dir, "server"))
	if err != nil {
		return nil, err
	}
	var extra map[string]serverProfile
	data, err := os.ReadFile(filepath.Join(dir, "servers.json"))
	if err == nil {
		err = json.Unmarshal(data, &extra)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("Ignoring extra servers: %v", err)
		extra = nil
	}
	servers := make(map[string]serverProfile)
	add := func(id string, p serverProfile, peer string) error {
		ip, err := netip.ParseAddr(p.Address)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || strings.TrimSpace(p.Label) == "" {
			return errors.New("expected a server label and unicast IPv4 address")
		}
		p.config, err = identity(dir, peer, false)
		if err != nil {
			return err
		}
		servers[id] = p
		return nil
	}
	legacy := serverProfile{Label: "VPS", Address: strings.TrimSpace(string(address))}
	if name, err := os.ReadFile(filepath.Join(dir, "label")); err == nil {
		if label := strings.TrimSpace(string(name)); serverLabel.MatchString(label) {
			legacy.Label = label
		}
	}
	if err := add(defaultProfile, legacy, "peer.pem"); err != nil {
		return nil, fmt.Errorf("VPS pairing: %w", err)
	}
	for id, p := range extra {
		if id == defaultProfile || !profileID.MatchString(id) {
			log.Printf("Ignoring invalid server ID %q", id)
			continue
		}
		if err := add(id, p, filepath.Join("peers", id+".pem")); err != nil {
			log.Printf("Ignoring server %q: %v", id, err)
		}
	}
	return servers, nil
}
