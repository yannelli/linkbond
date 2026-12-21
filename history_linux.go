package main

import (
	"syscall"
	"time"
)

const historyFile = configDir + "/history.bin"

// The Linux client unit can write only its runtime directory.
func openHistory(host bool) *history {
	if host {
		return newHistory("", "/run/linkbond/history-")
	}
	return newHistory(historyFile, "/var/run/linkbond-history-")
}

func (h *history) observe(now time.Time, r *report) {
	var info syscall.Sysinfo_t
	if syscall.Sysinfo(&info) != nil {
		return
	}
	boot := time.Duration(info.Uptime) * time.Second
	s := historySample{state: tunnelOff, mode: tunnelOff, profile: r.Profile, session: r.Since,
		rx: r.Rx, tx: r.Tx, rxRate: r.RxRate, txRate: r.TxRate}
	switch r.State {
	case "single":
		s.state = tunnelSingle
	case "redundant":
		s.state = tunnelRedundant
	case "bonded":
		s.state = tunnelBonded
	case "switching":
		s.state = tunnelRedundant
		if r.Mode == "bonded" {
			s.state = tunnelBonded
		}
	case "connecting":
		s.state = tunnelWaiting
	}
	if s.state != tunnelOff {
		s.mode = tunnelRedundant
		if r.Mode == "bonded" {
			s.mode = tunnelBonded
		}
	}
	for _, p := range r.Paths {
		if linkName.MatchString(p.Name) {
			s.links = append(s.links, historyLinkSample{name: p.Name, device: p.Device, excluded: p.Priority == "never",
				online: p.Online, rtt: p.RTT, jitter: p.Jitter, quality: p.quality, rx: p.Rx, tx: p.Tx, reconnects: p.Reconnects})
		}
	}
	h.record(now, boot, s)
	h.tick(now.UnixMilli(), boot)
}
