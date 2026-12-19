package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strconv"
)

// On the BE3600 the MPTCP subflow can lose SO_BINDTODEVICE. A source and
// destination specific lookup keeps the kernel on the WAN chosen by Dial.
type pin struct {
	Table    string `json:"table"`
	Protocol string `json:"protocol"`
	Dst      string `json:"dst"`
	Source   string `json:"prefsrc"`
	Device   string `json:"dev"`
	Gateway  string `json:"gateway"`
}

type pinRule struct {
	Table    string `json:"table"`
	Protocol string `json:"protocol"`
	Priority int    `json:"priority"`
	Src      string `json:"src"`
	Dst      string `json:"dst"`
}

func (p pin) rule(priority int) pinRule {
	return pinRule{p.Table, p.Protocol, priority, p.Source, p.Dst}
}
func (r pinRule) apply(action string) error {
	_, err := command("ip", "-4", "rule", action, "pref", strconv.Itoa(r.Priority), "from", r.Src, "to", r.Dst, "lookup", r.Table, "protocol", "231")
	return err
}
func (p pin) apply(action string) error {
	args := []string{"-4", "route", action, p.Dst, "table", p.Table, "proto", "231"}
	if action == "add" {
		if p.Gateway != "" {
			args = append(args, "via", p.Gateway)
		}
		args = append(args, "dev", p.Device, "src", p.Source)
	}
	_, err := command("ip", args...)
	return err
}

func pinTable(table string) bool {
	id, err := strconv.Atoi(table)
	return err == nil && id > 33000 && id < 34000
}

func syncPins(server string, links []uplink, vpn bool) error {
	priority := 32079
	if vpn {
		// Reach the bond server over the WAN even with a VPN default route.
		priority = 120
	}
	endpoint, err := netip.ParseAddr(server)
	if err != nil || !endpoint.Is4() {
		return fmt.Errorf("invalid server address")
	}
	wanted := make(map[string]pin)
	sources := make(map[string]bool)
	for _, link := range links {
		addr, err := netip.ParseAddr(link.Source)
		if err != nil || !addr.Is4() || sources[link.Source] {
			return fmt.Errorf("%s needs a distinct IPv4 source address", link.Device)
		}
		sources[link.Source] = true
		table := strconv.Itoa(33000 + link.Index)
		if !pinTable(table) {
			return fmt.Errorf("interface index out of range: %d", link.Index)
		}
		// A server on the same LAN is directly reachable, even when the
		// default route for this interface goes through a gateway.
		if link.Gateway != "" {
			dev, err := net.InterfaceByIndex(link.Index)
			if err != nil {
				return err
			}
			addrs, err := dev.Addrs()
			if err != nil {
				return err
			}
			for _, a := range addrs {
				if subnet, ok := a.(*net.IPNet); ok && subnet.Contains(endpoint.AsSlice()) {
					link.Gateway = ""
				}
			}
		}
		wanted[table] = pin{table, "231", server, link.Source, link.Device, link.Gateway}
	}
	var existing []pin
	var rules []pinRule
	data, err := command("ip", "-j", "-4", "-N", "route", "show", "table", "all")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &existing); err != nil {
		return err
	}
	data, err = command("ip", "-j", "-4", "-N", "rule", "show")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &rules); err != nil {
		return err
	}
	present := make(map[string]bool)
	selected := make(map[string]bool)
	for _, r := range rules {
		if (r.Priority != 32079 && r.Priority != 120) || r.Protocol != "231" || r.Dst != server || !pinTable(r.Table) {
			if _, ok := wanted[r.Table]; ok {
				return fmt.Errorf("routing table %s is already in use", r.Table)
			}
			continue
		}
		if r == wanted[r.Table].rule(priority) {
			selected[r.Table] = true
			continue
		}
		if err = r.apply("del"); err != nil {
			return err
		}
	}
	for _, p := range existing {
		if p.Protocol != "231" || p.Dst != server {
			if _, ok := wanted[p.Table]; ok {
				return fmt.Errorf("conflicting route in table %s", p.Table)
			}
			continue
		}
		if !pinTable(p.Table) {
			continue
		}
		if wanted[p.Table] == p {
			present[p.Table] = true
			continue
		}
		if err = p.apply("del"); err != nil {
			return err
		}
	}
	for table, p := range wanted {
		if !present[table] {
			if err = p.apply("add"); err != nil {
				return err
			}
		}
		if !selected[table] {
			if err = p.rule(priority).apply("add"); err != nil {
				return err
			}
		}
	}
	return nil
}
