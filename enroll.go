package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var serverLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,31}$`)

func writeAtomic(name string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".linkbond-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

func exists(name string) bool {
	_, err := os.Lstat(name)
	return !errors.Is(err, os.ErrNotExist)
}

// Validate the destination before consuming the server's one-time code.
func pairClient(ctx context.Context, dir, code, label string) (string, error) {
	invite, err := parseCode(code)
	if err != nil {
		return "", err
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = "My server"
	}
	if !serverLabel.MatchString(label) {
		return "", errors.New("Start the name with a letter or number. Use up to 32 letters, numbers, spaces, dots, hyphens or underscores.")
	}
	cert, err := localIdentity(dir)
	if err != nil {
		return "", fmt.Errorf("cannot load this device's identity: %w", err)
	}
	address := invite.address.String()
	id := defaultProfile
	server := filepath.Join(dir, "server")
	peer := filepath.Join(dir, "peer.pem")
	profiles := filepath.Join(dir, "servers.json")
	extra := make(map[string]json.RawMessage)
	if exists(server) {
		if exists(profiles) {
			raw, err := os.ReadFile(profiles)
			if err != nil || json.Unmarshal(raw, &extra) != nil || extra == nil {
				return "", errors.New("Repair servers.json before adding another server.")
			}
		}
		current, err := loadServers(dir)
		if err != nil || len(current) != len(extra)+1 {
			return "", errors.New("Check the existing server certificates before adding another server.")
		}
		for _, p := range current {
			if strings.EqualFold(p.Label, label) || p.Address == address {
				return "", errors.New("That server name or address is already in use. Check the server list.")
			}
		}
		id = fmt.Sprintf("s%x", invite.pin[:8])
		if err := os.MkdirAll(filepath.Join(dir, "peers"), 0700); err != nil {
			return "", err
		}
		peer = filepath.Join(dir, "peers", id+".pem")
	}
	if exists(peer) {
		return "", errors.New("This device already has a saved certificate. Check its pairing before continuing.")
	}
	pem, err := redeem(ctx, net.JoinHostPort(address, port), invite, cert)
	if err != nil {
		return "", err
	}
	if err = writeAtomic(peer, pem, 0644); err != nil {
		return "", err
	}
	if id == defaultProfile {
		if err = writeAtomic(filepath.Join(dir, "label"), []byte(label+"\n"), 0644); err == nil {
			err = writeAtomic(server, []byte(address+"\n"), 0644)
		}
	} else {
		extra[id], _ = json.Marshal(serverProfile{Label: label, Address: address})
		raw, _ := json.MarshalIndent(extra, "", "  ")
		err = writeAtomic(profiles, append(raw, '\n'), 0644)
	}
	if err != nil {
		os.Remove(peer)
		return "", err
	}
	return id, nil
}
