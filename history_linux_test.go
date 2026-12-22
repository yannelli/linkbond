package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryObservesStatusReports(t *testing.T) {
	views := filepath.Join(t.TempDir(), "history-")
	h := newHistory("", views)
	now := time.Now().Truncate(30 * time.Second).Add(10 * time.Second)
	quality := &probeQuality{measured: now, mos: 4.2}
	r := report{State: "switching", Mode: "bonded", Profile: "vps", Since: 1, Paths: []pathReport{
		{Name: "wan", Device: "eth0", Online: true, RTT: 30, quality: quality},
		{Name: "tethering", Device: "usb0", Priority: "never", EffectivePriority: "never"},
		{Name: "bad name", Device: "eth9", Online: true, quality: quality},
	}}
	r.Rx = 5000
	h.observe(now, &r)
	data, err := os.ReadFile(views + "hour.json")
	if err != nil {
		t.Fatal(err)
	}
	var v historyView
	if err = json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	last := len(v.Tunnel.Rx) - 1
	if len(v.Paths) != 1 || v.Paths[0].Name != "wan" || v.Paths[0].Online[last] == 0 || *v.Paths[0].RTT[last] != 30 {
		t.Fatalf("paths: %+v", v.Paths)
	}
	if v.Tunnel.Time["bonded"][last] == 0 || v.Tunnel.Rx[last] != 5000 || v.Events[0].State != "bonded" {
		t.Fatalf("a switch to Bonded should count as Bonded: %+v", v.Tunnel)
	}
	r = report{State: "paused", Mode: "redundant", Profile: "vps"}
	h.observe(now.Add(2*time.Second), &r)
	if h.mode != tunnelOff || h.paths[0].online {
		t.Fatal("a paused tunnel should record LinkBond as off")
	}
}
