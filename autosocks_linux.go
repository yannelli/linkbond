package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
)

type autoSocks struct {
	enabled bool
	host    string
	port    string
	mode    string
	links   map[string]bool
}

func (a *autoSocks) read() error {
	if _, err := os.Stat("/etc/config/autosocks"); os.IsNotExist(err) {
		return nil
	}
	raw, err := command("uci", "-q", "show", "autosocks.main")
	if err != nil {
		return errors.New("cannot read Auto SOCKS settings")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, _ := strings.Cut(line, "=")
		value = strings.Trim(value, "'")
		switch key {
		case "autosocks.main.enabled":
			a.enabled = value == "1"
		case "autosocks.main.host":
			a.host = value
		case "autosocks.main.port":
			a.port = value
		case "autosocks.main.mode":
			a.mode = value
		}
	}
	return nil
}

func (a autoSocks) route(tailscale bool) (uplink, error) {
	if !a.enabled {
		return uplink{}, nil
	}
	// Mirror the plugin's physical route, including the Tailscale bypass mark.
	args := []string{"-j", "-4", "route", "get", "1.1.1.1"}
	if a.mode == "both" || a.mode == "tailscale" {
		if tailscale {
			return uplink{}, errors.New("Choose Tailscale in only one app. To use it over LinkBond, turn off Auto SOCKS and require the proxy under Link priorities.")
		}
		args = append(args, "mark", "0x80000")
	}
	data, err := command("ip", args...)
	var routes []uplink
	if err != nil || json.Unmarshal(data, &routes) != nil || len(routes) != 1 || routes[0].Device == "" {
		return uplink{}, errors.New("waiting for the Auto SOCKS uplink")
	}
	dev := routes[0].Device
	if dev == "lo" || strings.HasPrefix(dev, "br-") || strings.HasPrefix(dev, "wg") || strings.HasPrefix(dev, "tun") || strings.HasPrefix(dev, "tailscale") {
		return uplink{}, errors.New("waiting for a physical Auto SOCKS uplink")
	}
	return routes[0], nil
}

func (a autoSocks) endpoint(wan, selected uplink) string {
	if selected.Device != "" && wan.Device == selected.Device {
		wan.Gateway = selected.Gateway
	} else if !a.links[wan.Name] {
		return ""
	}
	host := a.host
	if host == "" {
		host = wan.Gateway
	}
	// Even incomplete settings must go through proxy validation, never direct dialing.
	return net.JoinHostPort(host, a.port)
}

func speedUplink(device string) (uplink, error) {
	wan := uplink{Device: device}
	if device == tunnel {
		return wan, nil
	}
	if _, err := os.Stat("/etc/config"); os.IsNotExist(err) {
		return wan, nil
	}
	s, err := readSettings(false)
	if err != nil {
		return uplink{}, err
	}
	var watch routerWatch
	watch.wanChanged("/proc/gl-kmwan/status")
	links, _, err := s.discover(&watch)
	if err != nil {
		return uplink{}, err
	}
	for _, link := range links {
		if link.Device == device && s.enabled && s.priorities[link.Name] != "never" {
			return link, nil
		}
	}
	return uplink{}, errors.New("speed test link unavailable")
}
