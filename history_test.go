package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type historyClock struct {
	h    *history
	wall time.Time
	boot time.Duration
}

// sample advances both clocks by step, then moves only the wall clock by jump.
func (c *historyClock) sample(step, jump time.Duration, s historySample) {
	c.wall, c.boot = c.wall.Add(step+jump), c.boot+step
	c.h.record(c.wall, c.boot, s)
}

func onlineLink(name string, at time.Time, rtt float64, late uint32) historyLinkSample {
	return historyLinkSample{name: name, device: "dev-" + name, online: true, rtt: rtt, jitter: 2,
		quality: &probeQuality{measured: at, mos: 4.3, late: late}}
}

func bonded(links ...historyLinkSample) historySample {
	return historySample{state: tunnelBonded, mode: tunnelBonded, profile: "vps", session: 1, links: links}
}

func bucketAt(t *testing.T, v historyView, at time.Time) int {
	t.Helper()
	i := int((at.Unix() - v.Start) / v.Width)
	if i < 0 || i >= len(v.Tunnel.Rx) {
		t.Fatalf("%s is outside the %s view", at, v.Range)
	}
	return i
}

func covered(p historyPathView, i int) float64 {
	return p.Online[i] + p.Degraded[i] + p.Offline[i]
}

func TestHistoryBucketsKeepExactSumsAndShortDropouts(t *testing.T) {
	start := time.Date(2026, 12, 1, 12, 0, 1, 0, time.UTC)
	c := &historyClock{h: newHistory("", ""), wall: start.Add(-2 * time.Second), boot: time.Minute}
	for k := range 300 {
		at := c.wall.Add(2 * time.Second)
		link := onlineLink("wan", at, float64(20+40*(k%2)), 0)
		if k == 50 {
			link.quality.late = 1
		}
		if k == 100 {
			link.online = false
		}
		s := bonded(link)
		s.rx = uint64(1000 * (k + 1))
		c.sample(2*time.Second, 0, s)
	}
	now := c.wall.UnixMilli()
	var totals [len(historyRanges)]historyStats
	for r, ring := range c.h.live.rings() {
		sum := &totals[r]
		for _, b := range ring {
			l := b.Links[0]
			sum.Online += l.Online + l.Degraded + l.Offline
			sum.Offline += l.Offline
			sum.Downs += l.Downs
			sum.Measured += l.Measured
			sum.RTTSum += l.RTTSum
			sum.RTTMax = max(sum.RTTMax, l.RTTMax)
			sum.Rx += b.Tunnel.Rx
		}
		if *sum != totals[0] {
			t.Fatalf("%s range totals %+v differ from the hour range %+v", historyRanges[r].name, *sum, totals[0])
		}
	}
	if s := totals[0]; s.Online != 6000 || s.Offline != 20 || s.Downs != 1 || s.Measured != 299 || s.RTTSum != 119800 ||
		s.RTTMax != 600 || s.Rx != 300000 {
		t.Fatalf("unexpected totals %+v", s)
	}

	hour := c.h.view(0, now)
	wan := hour.Paths[0]
	edge := bucketAt(t, hour, start.Add(-2*time.Second))
	if covered(wan, edge) != 1 || covered(wan, edge+1) != 30 || covered(wan, len(wan.Online)-1) != 29 {
		t.Fatalf("samples were not split at bucket edges: %v", wan.Online[edge:])
	}
	late := bucketAt(t, hour, start.Add(100*time.Second))
	if *wan.Late[late] != 3.3 || wan.Degraded[late] != 2 || *wan.RTTMax[late] != 60 || *wan.RTTMin[late] != 20 {
		t.Fatalf("late probe bucket: late %v, degraded %v", *wan.Late[late], wan.Degraded[late])
	}
	week := c.h.view(2, now)
	i := bucketAt(t, week, start)
	if p := week.Paths[0]; p.Offline[i] != 2 || p.Downs[i] != 1 || *p.RTT[i] != 40.1 || *p.MOSMin[i] != 4.3 {
		t.Fatalf("week bucket lost the dropout or weighted average: %+v", p)
	}
	data, err := json.Marshal(hour)
	if err != nil || !strings.Contains(string(data), `"rtt":[null,`) || !strings.Contains(string(data), `"kind":"down","link":"wan"`) {
		t.Fatal("the hour view lacks empty buckets or the dropout event")
	}
	if len(week.Events) != 1 || week.Events[0].Kind != "start" {
		t.Fatalf("the week should list LinkBond events only: %+v", week.Events)
	}
}

func TestHistoryPersistsAndIgnoresDamagedFiles(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	file := filepath.Join(dir, "history.bin")
	views := filepath.Join(dir, "view-")
	c := &historyClock{h: newHistory(file, views), wall: time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), boot: time.Hour}
	for range 600 {
		c.sample(2*time.Second, 0, bonded(onlineLink("wan", c.wall.Add(2*time.Second), 30, 0)))
		c.h.tick(c.wall.UnixMilli(), c.boot)
	}
	if _, err := os.Stat(views + "week.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("no flush after 15 minutes:", err)
	}
	now := c.wall.UnixMilli()
	if err := c.h.save(now); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(c.h.view(1, now))
	restored := newHistory(file, "")
	if got, _ := json.Marshal(restored.view(1, now)); !bytes.Equal(got, want) || logs.Len() != 0 {
		t.Fatalf("restored view differs:\n%s\n%s\n%s", got, want, logs.String())
	}
	saved, _ := os.ReadFile(file)
	t.Logf("history file: %d bytes compressed, %d bytes raw", len(saved), binary.Size(historyData{}))

	future := func() []byte {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		binary.Write(z, binary.LittleEndian, historyHeader{historyMagic, historyVersion + 1})
		z.Write(make([]byte, 64))
		z.Close()
		return buf.Bytes()
	}
	flipped := bytes.Clone(saved)
	flipped[len(flipped)/2] ^= 0xff
	for name, data := range map[string][]byte{
		"truncated": saved[:len(saved)/2], "flipped": flipped, "future": future(), "garbage": []byte("not history"), "empty": nil,
	} {
		logs.Reset()
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		h := newHistory(file, "")
		v := h.view(0, now)
		if len(v.Paths) != 0 || len(v.Events) != 0 || strings.Count(logs.String(), "Starting a new history") != 1 {
			t.Fatalf("%s file: %d paths, log %q", name, len(v.Paths), logs.String())
		}
		h.record(c.wall, c.boot, bonded(onlineLink("wan", c.wall, 30, 0)))
		if err := h.save(now); err != nil {
			t.Fatal(err)
		}
		if newHistory(file, "").view(0, now).Paths[0].Name != "wan" {
			t.Fatalf("%s file was not replaced", name)
		}
	}
}

func TestHistoryClockJumpsAndGaps(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history.bin")
	first := &historyClock{h: newHistory(file, ""), wall: time.Date(2026, 12, 1, 10, 0, 1, 0, time.UTC).Add(-2 * time.Second), boot: time.Hour}
	for range 60 {
		first.sample(2*time.Second, 0, bonded(onlineLink("wan", first.wall.Add(2*time.Second), 30, 0)))
	}
	if err := first.h.save(first.wall.UnixMilli()); err != nil {
		t.Fatal(err)
	}

	// After a reboot the clock resumes near the last write until NTP steps it.
	c := &historyClock{h: newHistory(file, ""), wall: first.wall.Add(28 * time.Second), boot: 38 * time.Second}
	waiting := historySample{state: tunnelWaiting, profile: "vps", links: []historyLinkSample{{name: "wan", device: "dev-wan"}}}
	for range 30 {
		c.sample(2*time.Second, 0, waiting)
	}
	c.sample(2*time.Second, 3*time.Hour, bonded(onlineLink("wan", c.wall.Add(3*time.Hour+2*time.Second), 30, 0)))
	for range 29 {
		c.sample(2*time.Second, 0, bonded(onlineLink("wan", c.wall.Add(2*time.Second), 30, 0)))
	}
	day := c.h.view(1, c.wall.UnixMilli())
	before := bucketAt(t, day, first.wall)
	after := bucketAt(t, day, c.wall)
	wan := day.Paths[0]
	if wan.Online[before] != 119 || wan.Offline[before] != 0 || wan.Offline[after] != 60 || wan.Online[after] != 60 {
		t.Fatalf("records before NTP were not moved: before %v/%v, after %v/%v",
			wan.Online[before], wan.Offline[before], wan.Online[after], wan.Offline[after])
	}
	for i := before + 1; i < after; i++ {
		if covered(wan, i) != 0 || day.Tunnel.Time["off"][i] != 0 {
			t.Fatalf("power-off gap at bucket %d shows data", i)
		}
	}
	if e := day.Events; len(e) != 5 || e[0].Kind != "start" || e[2].Kind != "start" || e[2].At != c.wall.Unix()-118 {
		t.Fatalf("events: %+v", e)
	}

	c.sample(2*time.Second, -time.Hour, bonded(onlineLink("wan", c.wall.Add(2*time.Second-time.Hour), 30, 0)))
	day = c.h.view(1, c.wall.UnixMilli())
	if i := bucketAt(t, day, c.wall); covered(day.Paths[0], i) != 122 {
		t.Fatalf("records did not follow the clock back: %v", day.Paths[0].Online)
	}

	// A suspended host keeps both clocks moving, so the gap stays empty.
	c.sample(time.Hour, 0, bonded(onlineLink("wan", c.wall.Add(time.Hour), 30, 0)))
	hour := c.h.view(0, c.wall.UnixMilli())
	p := hour.Paths[0]
	for i := range len(p.Online) - 1 {
		if covered(p, i) != 0 {
			t.Fatalf("a suspended hour should show no data: %v", p.Online)
		}
	}
	if covered(p, len(p.Online)-1) != 2 {
		t.Fatalf("the sample after a suspend should cover one interval: %v", p.Online)
	}
}

func TestHistoryLinksFollowNamesAndExpire(t *testing.T) {
	c := &historyClock{h: newHistory("", ""), wall: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), boot: time.Hour}
	links := func(names ...string) []historyLinkSample {
		var list []historyLinkSample
		for _, name := range names {
			list = append(list, onlineLink(name, c.wall.Add(2*time.Second), 25, 0))
		}
		return list
	}
	names := []string{"wan", "secondwan", "wwan", "tethering", "modem_1", "modem_2", "usb0", "eth3"}
	c.sample(2*time.Second, 0, bonded(links(names...)...))
	c.sample(2*time.Second, 0, bonded(links(append(names[1:], "modem_3")...)...))
	if c.h.find("wan") >= 0 || c.h.find("modem_3") < 0 {
		t.Fatal("a new link should replace the link seen longest ago")
	}
	for _, e := range c.h.events {
		if e.Link != 0 && c.h.links[e.Link-1].name() == "modem_3" && e.Kind != eventUp {
			t.Fatalf("the replaced link's events were kept: %+v", e)
		}
	}

	never := onlineLink("secondwan", c.wall, 25, 0)
	never.excluded = true
	c.sample(2*time.Second, 0, bonded(append(links("wwan", "tethering", "modem_1", "modem_2", "usb0", "eth3", "modem_3"), never)...))
	c.sample(2*time.Second, 0, bonded(links("wwan", "tethering", "modem_1", "modem_2", "usb0", "eth3")...))
	c.sample(2*time.Second, 0, historySample{state: tunnelOff, profile: "vps"})
	hour := c.h.view(0, c.wall.UnixMilli())
	for _, p := range hour.Paths {
		last := len(p.Online) - 1
		switch p.Name {
		case "secondwan":
			if p.Offline[last] != 0 || p.Online[last] != 4 {
				t.Fatalf("a Never link counted as offline: %+v", p)
			}
		case "modem_3":
			if p.Offline[last] != 2 || p.Downs[last] != 1 {
				t.Fatalf("a missing link should be offline while LinkBond runs: %+v", p)
			}
		default:
			if covered(p, last) != 8 {
				t.Fatalf("%s should have no data while LinkBond is off: %+v", p.Name, p.Online)
			}
		}
	}

	c.sample(170*time.Hour, 0, bonded(links("wwan")...))
	if c.h.find("tethering") >= 0 || c.h.find("wwan") < 0 {
		t.Fatal("links unseen for a week should expire")
	}
	if v := c.h.view(2, c.wall.UnixMilli()); len(v.Paths) != 1 || v.Paths[0].Name != "wwan" {
		t.Fatalf("expired links remain in the week view: %+v", v.Paths)
	}
}
