package main

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
)

type hostNextHop struct {
	uplink
	Flags []string
	Via   json.RawMessage
}

func (h hostNextHop) usable() bool {
	return h.Via == nil && !slices.Contains(h.Flags, "dead") && !slices.Contains(h.Flags, "linkdown")
}

func discoverHost() ([]uplink, error) {
	raw, err := command("ip", "-j", "-4", "route", "show", "table", "main", "default")
	if err != nil {
		return nil, err
	}
	var routes []struct {
		hostNextHop
		Dst, Type string
		Metric    uint32
		Nexthops  []hostNextHop
	}
	if err = json.Unmarshal(raw, &routes); err != nil {
		return nil, err
	}
	sort.SliceStable(routes, func(i, j int) bool { return routes[i].Metric < routes[j].Metric })

	raw, err = command("ip", "-j", "-4", "address", "show", "up")
	if err != nil {
		return nil, err
	}
	var devices []struct {
		Ifindex           int
		Ifname, Operstate string
		Flags             []string
		Addresses         []struct {
			Local, Scope                     string
			Tentative, Dadfailed, Deprecated bool
		} `json:"addr_info"`
	}
	if err = json.Unmarshal(raw, &devices); err != nil {
		return nil, err
	}
	available := make(map[string][]uplink)
	for _, d := range devices {
		if d.Ifindex <= 0 || d.Ifname == tunnel || d.Operstate == "DOWN" || !slices.Contains(d.Flags, "UP") ||
			slices.Contains(d.Flags, "LOOPBACK") || slices.Contains(d.Flags, "NO-CARRIER") {
			continue
		}
		for _, a := range d.Addresses {
			ip, err := netip.ParseAddr(a.Local)
			if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || a.Scope != "global" || a.Tentative || a.Dadfailed || a.Deprecated {
				continue
			}
			available[d.Ifname] = append(available[d.Ifname], uplink{Name: d.Ifname, Device: d.Ifname, Index: d.Ifindex, Source: a.Local})
		}
	}

	var links []uplink
	used := make(map[string]bool)
	for _, r := range routes {
		if r.Dst != "default" || (r.Type != "" && r.Type != "unicast") || !r.usable() {
			continue
		}
		next := r.Nexthops
		if len(next) == 0 {
			next = []hostNextHop{r.hostNextHop}
		}
		for _, h := range next {
			if !h.usable() {
				continue
			}
			for _, wan := range available[h.Device] {
				if used[wan.Source] || (r.Source != "" && r.Source != wan.Source) {
					continue
				}
				wan.Gateway = h.Gateway
				links = append(links, wan)
				used[wan.Source] = true
				delete(available, h.Device)
				break
			}
		}
	}
	return links, nil
}

var bypassIPv4 = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
}

type hostPolicy struct {
	kind string
	spec string
}

func hostRoutes(server string, up bool) error {
	ip, err := netip.ParseAddr(server)
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
		return fmt.Errorf("expected a unicast IPv4 server address")
	}
	var want []hostPolicy
	for _, dst := range append(bypassIPv4, server) {
		want = append(want, hostPolicy{"route", "throw " + dst + " table 32080 proto 231"})
	}
	// Look up specific main routes and SSH first. Only unbound local flows and
	// their subsequent lookups with the tunnel source may use the new default.
	want = append(want,
		hostPolicy{"rule", "pref 32080 from all iif lo lookup 254 suppress_prefixlength 0 proto 231"},
		hostPolicy{"rule", "pref 32080 from all iif lo ipproto tcp sport 22 lookup 254 proto 231"},
		hostPolicy{"rule", "pref 32080 from all iif lo ipproto tcp dport 22 lookup 254 proto 231"},
		hostPolicy{"route", "default dev " + tunnel + " table 32080 proto 231 scope link src " + clientIP},
		hostPolicy{"rule", "pref 32081 from " + clientIP + " iif lo lookup 32080 proto 231"},
		hostPolicy{"rule", "pref 32081 from 0.0.0.0 iif lo lookup 32080 proto 231"},
	)

	present, err := inspectHostPolicy(want)
	if err != nil {
		return err
	}
	action := "add"
	if !up {
		action = "del"
		slices.Reverse(want)
	}
	for _, item := range want {
		if present[item] == up {
			continue
		}
		args := append([]string{"-4", item.kind, action}, strings.Fields(item.spec)...)
		if _, err = command("ip", args...); err != nil {
			return err
		}
	}
	return nil
}

func inspectHostPolicy(want []hostPolicy) (map[hostPolicy]bool, error) {
	present := make(map[hostPolicy]bool)
	for _, query := range []string{"rule show", "route show table all"} {
		args := strings.Fields(query)
		kind := args[0]
		// -N bypasses local names for protocol 231 and the routing tables.
		raw, err := command("ip", append([]string{"-4", "-N", "-o"}, args...)...)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			spec := strings.Join(strings.Fields(line), " ")
			if kind == "rule" {
				pref, rest, _ := strings.Cut(spec, ": ")
				if pref != "32080" && pref != "32081" && !strings.Contains(spec+" ", " lookup 32080 ") {
					continue
				}
				spec = "pref " + pref + " " + strings.Replace(rest, " ipproto ipproto-6 ", " ipproto tcp ", 1)
			} else {
				if !strings.Contains(spec+" ", " table 32080 ") {
					continue
				}
				if dst, ok := strings.CutPrefix(spec, "9 "); ok {
					spec = "throw " + dst
				}
				spec = strings.Replace(spec, " scope 253 ", " scope link ", 1)
			}
			item := hostPolicy{kind, spec}
			if present[item] || !slices.Contains(want, item) {
				return nil, fmt.Errorf("conflicting IPv4 %s: %s", kind, line)
			}
			present[item] = true
		}
	}
	return present, nil
}
