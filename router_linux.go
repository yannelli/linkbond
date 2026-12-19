package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"time"
)

const routes = "/usr/libexec/linkbond-routes"
const statusPath = "/var/run/linkbond.json"
const hostStatus = "/run/linkbond/status.json"

type uplink struct {
	Name    string
	Device  string `json:"dev"`
	Source  string `json:"prefsrc"`
	Gateway string `json:"gateway"`
	Proxy   string `json:"-"`
	Index   int
}

type totals struct {
	Tx     uint64 `json:"tx"`
	Rx     uint64 `json:"rx"`
	TxRate uint64 `json:"txRate"`
	RxRate uint64 `json:"rxRate"`
}

type sample struct {
	tx, rx uint64
	at     time.Time
}

func (s *sample) measure(c *counters) totals {
	now := time.Now()
	t := totals{Tx: c.tx.Load(), Rx: c.rx.Load()}
	if !s.at.IsZero() {
		sec := now.Sub(s.at).Seconds()
		t.TxRate = uint64(float64(t.Tx-s.tx) / sec)
		t.RxRate = uint64(float64(t.Rx-s.rx) / sec)
	}
	*s = sample{t.Tx, t.Rx, now}
	return t
}

type pathReport struct {
	totals
	Name              string  `json:"name"`
	Device            string  `json:"device"`
	ISP               string  `json:"isp,omitempty"`
	Priority          string  `json:"priority"`
	EffectivePriority string  `json:"effectivePriority"`
	Standby           bool    `json:"standby"`
	Online            bool    `json:"online"`
	MPTCP             bool    `json:"mptcp"`
	AutoSocks         bool    `json:"autoSocks,omitempty"`
	RTT               float64 `json:"rtt"`
	Jitter            float64 `json:"jitter"`
	MOS               float64 `json:"mos"`
	Drops             uint64  `json:"drops"`
	Reconnects        uint64  `json:"reconnects"`
	Error             string  `json:"error"`
}

type report struct {
	totals
	Updated          int64             `json:"updated"`
	State            string            `json:"state"`
	Mode             string            `json:"mode"`
	TargetMode       string            `json:"targetMode"`
	Message          string            `json:"message"`
	Server           string            `json:"server"`
	Profile          string            `json:"profile"`
	Servers          map[string]string `json:"servers"`
	Since            int64             `json:"since"`
	Duplicates       uint64            `json:"duplicates"`
	RemoteDuplicates uint64            `json:"remoteDuplicates"`
	Paths            []pathReport      `json:"paths"`
}

func (r report) save(file string) error {
	r.Updated = time.Now().Unix()
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeAtomic(file, data, 0644)
}

type settings struct {
	host       bool
	enabled    bool
	client     string
	mode       string
	profile    string
	priorities map[string]string
	vpn        routerVPN
	socks      autoSocks
}

func readSettings(host bool) (settings, error) {
	s := settings{profile: defaultProfile, mode: "redundant", host: host}
	if host {
		s.enabled = true
		data, err := os.ReadFile(configDir + "/mode")
		s.mode = strings.TrimSpace(string(data))
		if err == nil && s.mode != "balanced" && s.mode != "bonded" && s.mode != "redundant" {
			err = errors.New("run linkbond setup to choose a valid mode")
		}
		if err == nil {
			s.priorities, err = readPriorities(priorityFile)
		}
		return s, err
	}
	raw, err := command("uci", "-q", "show", "linkbond.main")
	if err != nil {
		return s, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, _ := strings.Cut(line, "=")
		v = strings.Trim(v, "'")
		switch k {
		case "linkbond.main.enabled":
			s.enabled = v == "1"
		case "linkbond.main.client":
			s.client = v
		case "linkbond.main.mode":
			s.mode = v
		case "linkbond.main.profile":
			s.profile = v
		case "linkbond.main.tailscale":
			s.vpn.tailscale = v == "1"
		case "linkbond.main.wireguard":
			s.vpn.wireguard = v == "1"
		case "linkbond.main.vpn_fallback":
			if v != "wan" && v != "block" {
				return s, errors.New("choose a valid router VPN fallback")
			}
			s.vpn.block = v == "block"
		case "linkbond.main.socks_links":
			s.socks.links = make(map[string]bool)
			for _, name := range strings.Fields(v) {
				if !linkName.MatchString(name) {
					return s, errors.New("check the Auto SOCKS link names")
				}
				s.socks.links[name] = true
			}
		case "linkbond.main.priorities":
			s.priorities, err = parsePriorities(v)
			if err != nil {
				return s, err
			}
		}
	}
	if s.enabled {
		err = s.socks.read()
	}
	return s, err
}

func (s settings) discover(w *routerWatch) ([]uplink, string, error) {
	if s.host {
		links, err := discoverHost()
		return links, "", err
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, "", err
	}
	active := make(map[string]int)
	for _, dev := range interfaces {
		if dev.Flags&net.FlagUp == 0 {
			continue
		}
		if reason := s.vpn.pauseReason(dev.Name); reason != "" {
			return nil, reason, nil
		}
		if strings.HasPrefix(dev.Name, "wgclient") || dev.Name == "tailscale0" || dev.Name == tunnel {
			continue
		}
		active[dev.Name] = dev.Index
	}
	if w.wanErr != nil {
		return nil, "", w.wanErr
	}
	raw, err := command("ip", "-j", "-4", "route", "show", "table", "main", "default")
	if err != nil {
		return nil, "", err
	}
	var entries []uplink
	if err = json.Unmarshal(raw, &entries); err != nil {
		return nil, "", err
	}
	proxyRoute, err := s.socks.route(s.vpn.tailscale)
	if err != nil {
		return nil, "", err
	}
	var links []uplink
	for _, wan := range entries {
		wan.Name = w.wanNames[wan.Device]
		wan.Index = active[wan.Device]
		if wan.Name == "" || wan.Index == 0 {
			continue
		}
		if wan.Source == "" {
			dev, err := net.InterfaceByIndex(wan.Index)
			if err != nil {
				continue
			}
			addresses, err := dev.Addrs()
			if err != nil {
				continue
			}
			for _, addr := range addresses {
				ip, _, err := net.ParseCIDR(addr.String())
				if err == nil && ip.To4() != nil {
					wan.Source = ip.String()
					break
				}
			}
			if wan.Source == "" {
				continue
			}
		}
		wan.Proxy = s.socks.endpoint(wan, proxyRoute)
		delete(active, wan.Device)
		links = append(links, wan)
	}
	return links, "", nil
}

type path struct {
	uplink
	stats  health
	isp    ispCache
	last   sample
	ctx    context.Context
	cancel context.CancelFunc
}

func (p *path) connect(ctx context.Context, b *bond, server string, config *tls.Config) {
	for ctx.Err() == nil {
		raw, err := dialWAN(ctx, p.uplink, net.JoinHostPort(server, port), true)
		if err == nil {
			p.stats.problem.Store("")
			err = b.runLane(ctx, tls.Client(raw, config), uint32(p.Index), &p.stats)
		}
		if err != nil {
			p.stats.problem.Store(err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (p *path) snapshot() pathReport {
	s := &p.stats
	msg, _ := s.problem.Load().(string)
	connections := s.connects.Load()
	if connections > 0 {
		connections--
	}
	return pathReport{
		totals: p.last.measure(&s.counters), Name: p.Name, Device: p.Device,
		Online: s.online.Load(), MPTCP: p.Proxy == "" && s.mptcp.Load(), AutoSocks: p.Proxy != "",
		RTT: float64(s.rtt.Load()) / 1e6, Jitter: float64(s.jitter.Load()) / 1e6,
		Drops: s.drops.Load(), Reconnects: connections, Error: msg,
	}
}

type session struct {
	b             *bond
	tun           *os.File
	paths         map[string]*path
	last          sample
	since         int64
	routed        bool
	autoRedundant bool
	fault         chan error
}

func startSession() (*session, error) {
	tun, err := openTunnel(false)
	if err != nil {
		return nil, err
	}
	s := &session{
		b: newBond(tun, false), tun: tun, paths: make(map[string]*path),
		since: time.Now().Unix(), fault: make(chan error, 1),
	}
	go func() { s.fault <- s.b.sendPackets() }()
	return s, nil
}

func (s *session) close() {
	for _, p := range s.paths {
		p.cancel()
	}
	s.tun.Close()
}

func (s *session) reconcile(ctx context.Context, links []uplink, desired settings, config *tls.Config, server string) error {
	priorities := desired.priorities
	pending := make(map[string]uplink)
	direct := make([]uplink, 0, len(links))
	for _, wan := range links {
		if priorities[wan.Name] == "never" {
			continue
		}
		pending[wan.Device] = wan
		if wan.Proxy == "" {
			direct = append(direct, wan)
		}
	}
	for device, p := range s.paths {
		if p.uplink != pending[device] {
			p.cancel()
			delete(s.paths, device)
		}
	}
	if err := syncPins(server, direct, desired.vpn.selected()); err != nil {
		return err
	}
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	for _, wan := range pending {
		p := s.paths[wan.Device]
		if p == nil {
			pc, cancel := context.WithCancel(ctx)
			p = &path{uplink: wan, ctx: pc, cancel: cancel}
			s.paths[wan.Device] = p
			go p.connect(pc, s.b, server, config)
		}
		switch effectivePriority(wan.Name, priorityFor(priorities, wan.Name)) {
		case "secondary":
			p.stats.tier = secondary
		case "backup":
			p.stats.tier = backup
		default:
			p.stats.tier = primary
		}
	}
	return nil
}

func (s settings) route(server string, up bool) error {
	if s.host {
		return hostRoutes(server, up)
	}
	if up {
		args := []string{"up", s.client}
		if s.vpn.tailscale {
			args = append(args, "tailscale")
		}
		if s.socks.enabled && s.socks.mode == "tcp" {
			args = append(args, "autosocks")
		}
		_, err := command(routes, args...)
		return err
	}
	_, err := command(routes, "down")
	return err
}

func cleanupHost(server string) error {
	return errors.Join(hostRoutes(server, false), syncPins(server, nil, false))
}

func (s *session) update(ctx context.Context, links []uplink, desired settings, config *tls.Config, r *report, refresh bool) error {
	select {
	case err := <-s.fault:
		return err
	default:
	}
	if refresh {
		if err := s.reconcile(ctx, links, desired, config, r.Server); err != nil {
			return err
		}
	}
	for _, wan := range links {
		if desired.priorities[wan.Name] == "never" {
			r.Paths = append(r.Paths, pathReport{Name: wan.Name, Device: wan.Device, Priority: "never", EffectivePriority: "never"})
		}
	}
	r.Since = s.since
	r.totals = s.last.measure(&s.b.counters)
	r.Duplicates = s.b.duplicates.Load()
	r.RemoteDuplicates = s.b.remoteDuplicates.Load()
	var quality, standby networkQuality
	now := time.Now()
	s.b.mu.Lock()
	through := s.b.trafficTier(now)
	for _, p := range s.paths {
		snapshot := p.snapshot()
		snapshot.Priority = priorityFor(desired.priorities, p.Name)
		snapshot.EffectivePriority = effectivePriority(p.Name, snapshot.Priority)
		if snapshot.Online {
			snapshot.ISP = p.isp.current(p.ctx, p.uplink, now)
			group := &quality
			if p.stats.tier > through && snapshot.TxRate == 0 && snapshot.RxRate == 0 {
				snapshot.Standby = true
				group = &standby
			}
			snapshot.MOS = group.include(now, p.stats.quality.Load())
		}
		r.Paths = append(r.Paths, snapshot)
	}
	s.b.mu.Unlock()
	sort.Slice(r.Paths, func(i, j int) bool { return r.Paths[i].Device < r.Paths[j].Device })
	s.autoRedundant = desired.mode == "balanced" && quality.useCopies(s.autoRedundant)
	r.TargetMode = "redundant"
	if desired.mode == "bonded" || (desired.mode == "balanced" && !s.autoRedundant) {
		r.TargetMode = "bonded"
	}
	active, pending := s.b.requestMode(r.TargetMode == "bonded")
	if active {
		r.Mode = "bonded"
	}
	if quality.online+standby.online == 0 {
		if s.routed {
			if err := desired.route(r.Server, false); err != nil {
				return err
			}
			s.routed = false
		}
		r.State = "connecting"
		r.Message = "Waiting for a working WAN."
		if len(s.paths) == 0 && len(r.Paths) > 0 {
			r.Message = "All available links are set to Never."
		}
		if desired.vpn.selected() && desired.vpn.block {
			r.Message += " Selected VPN connections are blocked until LinkBond reconnects."
		} else {
			r.Message += " Native routing is active."
		}
		return nil
	}
	if refresh || !s.routed {
		if err := desired.route(r.Server, true); err != nil {
			return err
		}
		s.routed = true
	}
	if pending {
		r.State = "switching"
		r.Message = "Waiting for the server to confirm the new mode."
	} else if quality.online <= 1 {
		r.State = "single"
		r.Message = "One path is connected. Waiting for another WAN."
		if standby.online > 0 {
			r.Message = "One link is in use. Other connected links are on standby."
		}
	} else if active {
		r.State = "bonded"
		r.Message = "Splitting traffic across WANs as they deliver data."
		if desired.mode == "balanced" {
			r.Message = "Balanced is splitting traffic. It sends copies if every WAN scores below 3.6 for 6 seconds."
		}
	} else if s.autoRedundant {
		r.State = "redundant"
		r.Message = "Balanced is sending copies until one WAN scores at least 4.0 for 20 seconds."
	} else {
		r.State = "redundant"
		r.Message = "Sending a copy over each active link."
	}
	return nil
}

func manage(ctx context.Context, servers map[string]serverProfile, host bool) error {
	file := statusPath
	var watch *routerWatch
	if host {
		file = hostStatus
	} else {
		watch = watchRouter()
		defer watch.close()
	}
	labels := make(map[string]string)
	for id, server := range servers {
		labels[id] = server.Label
	}
	var s *session
	var current string
	stop := func() {
		if err := (settings{host: host}).route(servers[defaultProfile].Address, false); err != nil {
			log.Print(err)
		}
		if s != nil {
			s.close()
			s = nil
		}
		for _, server := range servers {
			if err := syncPins(server.Address, nil, false); err != nil {
				log.Print(err)
			}
		}
	}
	stop()
	defer stop()
	vpnDirty := !host
	var vpn routerVPN
	defer func() {
		if vpnDirty {
			if err := (routerVPN{}).sync(false); err != nil {
				log.Print(err)
			}
		}
	}()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var desired settings
	var links []uplink
	var pause string
	var policy vpnPolicy
	var err error
	for {
		refresh := host || watch.changed(time.Now()) || err != nil
		if refresh {
			desired, err = readSettings(host)
		}
		if err == nil {
			vpn = desired.vpn
			if !desired.enabled {
				vpn = routerVPN{}
			}
		}
		if s != nil && current != desired.profile {
			stop()
		}
		server, paired := servers[desired.profile]
		r := report{State: "off", Mode: "redundant", Server: server.Address,
			Profile: desired.profile, Servers: labels, Paths: []pathReport{}}
		if err == nil && desired.enabled && !paired {
			err = errors.New("Choose a paired LinkBond server.")
		}
		if desired.enabled && err == nil {
			if !host && watch.wanChanged("/proc/gl-kmwan/status") {
				refresh = true
			}
			if refresh {
				links, pause, err = desired.discover(watch)
			}
			if err == nil && pause != "" {
				r.State = "paused"
				r.Message = pause
			} else if err == nil {
				if s == nil {
					s, err = startSession()
					current = desired.profile
				}
				if err == nil {
					err = s.update(ctx, links, desired, server.config, &r, refresh)
				}
			}
		}
		if vpnDirty || vpn.selected() {
			online := err == nil && desired.enabled && r.State != "paused" && s != nil && s.routed
			vpnErr := policy.update(vpn, online, refresh)
			vpnDirty = vpn.selected() || vpnErr != nil
			err = errors.Join(err, vpnErr)
		}
		if err != nil {
			r.State = "error"
			r.Message = err.Error()
		}
		if s != nil && (!desired.enabled || err != nil || r.State == "paused") {
			stop()
		}
		if err := r.save(file); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
