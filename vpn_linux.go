package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type routerVPN struct {
	tailscale bool
	wireguard bool
	block     bool
}

func (v routerVPN) selected() bool { return v.tailscale || v.wireguard }

func (v routerVPN) pauseReason(name string) string {
	if strings.HasPrefix(name, "ovpnclient") {
		return "Turn off the OpenVPN client to resume LinkBond."
	}
	if strings.HasPrefix(name, "wgclient") && !v.wireguard {
		return "Select WireGuard under Router VPN clients or turn off the WireGuard client to resume LinkBond."
	}
	return ""
}

const tailscaleSelector = "fwmark 0x80000/0xff0000 iif lo"

// GL.iNet also uses WireGuard's default mark for unrelated traffic. Match the
// client socket's UDP source port, which stays the same when its peer roams.
func (v routerVPN) selectors() ([]string, error) {
	var selectors []string
	if v.tailscale {
		selectors = append(selectors, tailscaleSelector)
	}
	if !v.wireguard {
		return selectors, nil
	}
	data, err := command("wg", "show", "all", "listen-port")
	if err != nil {
		return nil, fmt.Errorf("check the router's WireGuard client: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "wgclient") {
			continue
		}
		if len(fields) != 2 || !linkName.MatchString(fields[0]) {
			return nil, errors.New("invalid WireGuard client interface")
		}
		port, err := strconv.ParseUint(fields[1], 10, 16)
		if err != nil {
			return nil, fmt.Errorf("invalid listen port for %s", fields[0])
		}
		if port == 0 {
			continue
		}
		raw, err := command("wg", "show", fields[0], "fwmark")
		if err != nil {
			return nil, err
		}
		selector := fmt.Sprintf("iif lo ipproto udp sport %d", port)
		if mark := strings.TrimSpace(string(raw)); mark != "off" {
			n, err := strconv.ParseUint(mark, 0, 32)
			if err != nil || n == 0 {
				return nil, fmt.Errorf("invalid packet mark for %s", fields[0])
			}
			selector = fmt.Sprintf("fwmark %#x %s", n, selector)
		}
		selectors = append(selectors, selector)
	}
	return selectors, nil
}

const (
	vpnDefault = "default dev tunbond table 32082 proto 231 scope link src " + clientIP
	vpnBlock4  = "unreachable default table 32082 proto 231 metric 32760"
	vpnBlock6  = "unreachable 2000::/3 table 32082 proto 231 metric 32760"
)

var wireguardSelector = regexp.MustCompile(`^(fwmark 0x[0-9a-f]{1,8} )?iif lo ipproto udp sport [1-9][0-9]{0,4}$`)

func (v routerVPN) sync(online bool) error {
	return new(vpnPolicy).update(v, online, true)
}

type vpnPolicy struct {
	vpn       routerVPN
	online    bool
	selectors []string
}

func (p *vpnPolicy) update(v routerVPN, online, refresh bool) error {
	// Changes to a WireGuard socket's mark or port need not emit route events.
	var selectors []string
	if online || v.block {
		var err error
		selectors, err = v.selectors()
		if err != nil {
			return err
		}
	}
	if !refresh && p.vpn == v && p.online == online && slices.Equal(p.selectors, selectors) {
		return nil
	}
	var routes4, routes6, rules6 []string
	if len(selectors) != 0 {
		for _, net := range bypassIPv4 {
			routes4 = append(routes4, "throw "+net+" table 32082 proto 231")
		}
		if v.block {
			// A higher metric keeps the guard in place even if tunbond disappears.
			routes4 = append(routes4, vpnBlock4)
			routes6, rules6 = []string{vpnBlock6}, selectors
		}
		if online {
			routes4 = append(routes4, vpnDefault)
		}
	}
	err := errors.Join(syncVPNFamily("-4", routes4, selectors), syncVPNFamily("-6", routes6, rules6))
	if err == nil {
		*p = vpnPolicy{v, online, selectors}
	}
	return err
}

func vpnRoute(family, spec string) (string, bool) {
	spec = strings.TrimSuffix(spec, " linkdown")
	if family == "-6" {
		spec = strings.TrimSuffix(spec, " pref medium")
		spec = strings.Replace(spec, " dev lo table ", " table ", 1)
	}
	if dst, ok := strings.CutPrefix(spec, "7 "); ok {
		spec = "unreachable " + dst
	}
	if family == "-6" {
		return spec, spec == vpnBlock6
	}
	spec = strings.Replace(spec, " scope 253 ", " scope link ", 1)
	if spec == vpnDefault || spec == vpnBlock4 {
		return spec, true
	}
	if dst, ok := strings.CutPrefix(spec, "9 "); ok {
		spec = "throw " + dst
	}
	net := strings.TrimSuffix(strings.TrimPrefix(spec, "throw "), " table 32082 proto 231")
	return spec, slices.Contains(bypassIPv4, net) && spec == "throw "+net+" table 32082 proto 231"
}

// Only remove exact LinkBond rules. In particular, never flush the router's
// policy tables or overwrite an existing fwmark on a WireGuard interface.
func syncVPNFamily(family string, routes, selectors []string) error {
	var existing, rules []string
	for _, kind := range []string{"rule", "route"} {
		args := []string{family, "-N", "-o", kind, "show"}
		if kind == "route" {
			args = append(args, "table", "all")
		}
		out, err := command("ip", args...)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(out), "\n") {
			spec := strings.Join(strings.Fields(line), " ")
			if kind == "rule" {
				if !strings.Contains(spec+" ", " lookup 32082 ") && !strings.HasPrefix(spec, "110:") {
					continue
				}
				spec = strings.Replace(spec, " ipproto ipproto-17 ", " ipproto udp ", 1)
				selector := strings.TrimSuffix(strings.TrimPrefix(spec, "110: from all "), " lookup 32082 proto 231")
				if spec == "110: from all "+selector+" lookup 32082 proto 231" && (selector == tailscaleSelector || wireguardSelector.MatchString(selector)) {
					rules = append(rules, selector)
					continue
				}
			} else {
				if !strings.Contains(spec+" ", " table 32082 ") {
					continue
				}
				if route, ok := vpnRoute(family, spec); ok {
					existing = append(existing, route)
					continue
				}
			}
			if len(selectors) != 0 {
				return fmt.Errorf("conflicting router VPN %s: %s", kind, line)
			}
		}
	}
	change := func(kind, action string, want, have []string) error {
		for _, spec := range want {
			if slices.Contains(have, spec) {
				continue
			}
			if kind == "rule" {
				spec = "pref 110 " + spec + " lookup 32082 proto 231"
			}
			if _, err := command("ip", append([]string{family, kind, action}, strings.Fields(spec)...)...); err != nil {
				return err
			}
		}
		return nil
	}
	if err := change("route", "add", routes, existing); err != nil {
		return err
	}
	if err := change("rule", "add", selectors, rules); err != nil {
		return err
	}
	if err := change("rule", "del", rules, selectors); err != nil {
		return err
	}
	return change("route", "del", existing, routes)
}
