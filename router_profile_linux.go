package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

type profileEdit struct {
	Profile, Label, Address string
	OldLabel, OldAddress    string
}

func routerProfile() error {
	result := json.NewEncoder(os.Stdout)
	fail := func(message string) error { return result.Encode(map[string]string{"error": message}) }
	var req profileEdit
	data, err := bufio.NewReader(io.LimitReader(os.Stdin, 1024)).ReadBytes('\n')
	if (err != nil && err != io.EOF) || len(data) >= 1024 || json.Unmarshal(data, &req) != nil {
		return fail("Check the server name and IPv4 address.")
	}
	lock, err := lockSetup()
	if err != nil {
		return fail(err.Error())
	}
	defer lock.Close()
	if settings, err := readSettings(false); err != nil || settings.enabled {
		return fail("Turn off LinkBond before editing a server.")
	}
	if err := updateProfile(configDir, req); err != nil {
		return fail(err.Error())
	}
	if settings, err := readSettings(false); err != nil || settings.enabled {
		return fail("Server saved. Turn off LinkBond and restart the service to load it.")
	}
	if _, err := command("/etc/init.d/linkbond", "restart"); err != nil {
		return fail("Server saved. Restart the router to load it.")
	}
	return result.Encode(map[string]any{"ok": true, "profile": req.Profile})
}

// A map unmarshal silently drops duplicate IDs or fields when rewriting the file.
func profileObject(data []byte) (map[string]json.RawMessage, error) {
	invalid := errors.New("Repair servers.json before editing a server.")
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') || !json.Valid(data) {
		return nil, invalid
	}
	values := make(map[string]json.RawMessage)
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		var raw json.RawMessage
		if err != nil || !ok || values[name] != nil || d.Decode(&raw) != nil {
			return nil, invalid
		}
		values[name] = raw
	}
	return values, nil
}

func updateProfile(dir string, req profileEdit) error {
	req.Label = strings.TrimSpace(req.Label)
	if !serverLabel.MatchString(req.Label) {
		return errors.New("Start the name with a letter or number. Use up to 32 letters, numbers, spaces, dots, hyphens or underscores.")
	}
	ip, err := netip.ParseAddr(req.Address)
	if err != nil || !validEndpoint(ip) {
		return errors.New("Enter the server's IPv4 address.")
	}
	profiles := filepath.Join(dir, "servers.json")
	var extra map[string]json.RawMessage
	if exists(profiles) {
		data, err := os.ReadFile(profiles)
		if err != nil {
			return err
		}
		extra, err = profileObject(data)
		if err != nil {
			return err
		}
	}
	current, err := loadServers(dir)
	if err != nil || len(current) != len(extra)+1 {
		return errors.New("Check the saved servers and their certificates before editing a server.")
	}
	old, ok := current[req.Profile]
	if !ok {
		return errors.New("Choose a paired LinkBond server.")
	}
	if (req.OldLabel != "" && req.OldLabel != old.Label) || (req.OldAddress != "" && req.OldAddress != old.Address) {
		return errors.New("This server changed. Cancel and open it again.")
	}
	for id, p := range current {
		if id != req.Profile && (strings.EqualFold(strings.TrimSpace(p.Label), req.Label) || p.Address == req.Address) {
			return errors.New("That server name or address is already in use. Check the server list.")
		}
	}
	if old.Label == req.Label && old.Address == req.Address {
		return errors.New("Change the server name or IPv4 address first.")
	}
	if req.Profile == defaultProfile {
		return updateDefaultProfile(dir, old, req)
	}
	fields, err := profileObject(extra[req.Profile])
	if err != nil {
		return err
	}
	for key := range fields {
		if (key != "label" && strings.EqualFold(key, "label")) || (key != "address" && strings.EqualFold(key, "address")) {
			return errors.New("Use lowercase label and address fields in servers.json before editing this server.")
		}
	}
	fields["label"], _ = json.Marshal(req.Label)
	fields["address"], _ = json.Marshal(req.Address)
	extra[req.Profile], _ = json.Marshal(fields)
	raw, err := json.MarshalIndent(extra, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(profiles, append(raw, '\n'), 0644)
}

func updateDefaultProfile(dir string, old serverProfile, req profileEdit) error {
	label := filepath.Join(dir, "label")
	if exists(label) {
		data, err := os.ReadFile(label)
		if err != nil || !serverLabel.MatchString(strings.TrimSpace(string(data))) {
			return errors.New("Repair the saved server name before editing this server.")
		}
	}
	server := filepath.Join(dir, "server")
	if old.Address != req.Address {
		if err := writeAtomic(server, []byte(req.Address+"\n"), 0644); err != nil {
			return err
		}
	}
	if old.Label != req.Label {
		if err := writeAtomic(label, []byte(req.Label+"\n"), 0644); err != nil {
			if old.Address != req.Address {
				return errors.Join(err, writeAtomic(server, []byte(old.Address+"\n"), 0644))
			}
			return err
		}
	}
	return nil
}
