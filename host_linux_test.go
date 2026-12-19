package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func hostIPFixture(t *testing.T) func() []string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const script = `#!/bin/sh
case "$*" in
    '-j -4 route show table main default') echo "$LB_DEFAULTS" ;;
    '-j -4 address show up') echo "$LB_ADDRESSES" ;;
    '-4 -N -o rule show') echo "$LB_RULES" ;;
    '-4 -N -o route show table all') echo "$LB_ROUTES" ;;
    '-4 route '*|'-4 rule '*) echo "$*" >> "$PATH/changes" ;;
    *) exit 1 ;;
esac
[ "$*" != "$LB_FAIL" ]
`
	if err := os.WriteFile(filepath.Join(dir, "ip"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return func() []string {
		t.Helper()
		log := filepath.Join(dir, "changes")
		data, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if len(data) == 0 {
			return nil
		}
		if err = os.Truncate(log, 0); err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestDiscoverHost(t *testing.T) {
	hostIPFixture(t)
	t.Setenv("LB_DEFAULTS", `[
		{"dst":"default","dev":"wan0","gateway":"192.0.2.254","metric":4294967295},
		{"dst":"default","dev":"wan1","gateway":"198.51.100.1","metric":300},
		{"dst":"default","dev":"wan0","gateway":"192.0.2.1","prefsrc":"192.0.2.3","metric":100},
		{"dst":"default","dev":"wan0","prefsrc":"192.0.2.99"},
		{"dst":"default","dev":"wan2","metric":400},
		{"dst":"default","dev":"wan3"},
		{"dst":"default","dev":"wan4","flags":["linkdown"]},
		{"dst":"default","dev":"tunbond"},
		{"dst":"default","metric":600,"nexthops":[{"dev":"wan4","flags":["dead"]},{"dev":"ppp0"}]}
	]`)
	t.Setenv("LB_ADDRESSES", `[
		{"ifindex":2,"ifname":"wan0","flags":["UP"],"addr_info":[{"local":"192.0.2.2","scope":"global"},{"local":"192.0.2.3","scope":"global"}]},
		{"ifindex":3,"ifname":"wan1","flags":["UP"],"addr_info":[{"local":"169.254.0.1","scope":"link"},{"local":"198.51.100.2","scope":"global"}]},
		{"ifindex":4,"ifname":"wan2","flags":["UP"],"addr_info":[{"local":"192.0.2.3","scope":"global"}]},
		{"ifindex":5,"ifname":"wan3","flags":["NO-CARRIER","UP"],"addr_info":[{"local":"192.0.2.5","scope":"global"}]},
		{"ifindex":6,"ifname":"wan4","flags":["UP"],"addr_info":[{"local":"192.0.2.6","scope":"global"}]},
		{"ifindex":7,"ifname":"ppp0","flags":["UP"],"operstate":"UNKNOWN","addr_info":[{"local":"192.0.2.7","scope":"global"}]},
		{"ifindex":8,"ifname":"tunbond","flags":["UP"],"addr_info":[{"local":"172.31.254.250","scope":"global"}]}
	]`)
	links, err := discoverHost()
	want := []uplink{
		{Name: "wan0", Device: "wan0", Source: "192.0.2.3", Gateway: "192.0.2.1", Index: 2},
		{Name: "wan1", Device: "wan1", Source: "198.51.100.2", Gateway: "198.51.100.1", Index: 3},
		{Name: "ppp0", Device: "ppp0", Source: "192.0.2.7", Index: 7},
	}
	if err != nil || !slices.Equal(links, want) {
		t.Fatalf("discovered %v, %v", links, err)
	}
	t.Setenv("LB_ADDRESSES", `[{"ifindex":9,"ifname":"wan1","flags":["UP"],"addr_info":[{"local":"198.51.100.8","scope":"global"}]}]`)
	if links, err = discoverHost(); err != nil || len(links) != 1 || links[0].Index != 9 || links[0].Source != "198.51.100.8" {
		t.Fatalf("hotplug: %v, %v", links, err)
	}
}

const hostEndpoint = "203.0.113.10"
const hostTestRules = `0: from all lookup 255
5270: from all lookup 52
32079: from 192.0.2.3 to 203.0.113.10 lookup 33002 proto 231
32766: from all lookup 254`

func TestHostRoutes(t *testing.T) {
	changes := hostIPFixture(t)
	t.Setenv("LB_RULES", hostTestRules)
	routes := "default via 192.0.2.1 dev wan0 metric 100\n203.0.113.10 via 192.0.2.1 dev wan0 table 33002 proto 231 src 192.0.2.3\n"
	t.Setenv("LB_ROUTES", routes)
	apply := func(up bool) []string {
		t.Helper()
		if err := hostRoutes(hostEndpoint, up); err != nil {
			t.Fatal(err)
		}
		return changes()
	}
	if got := apply(false); len(got) != 0 {
		t.Fatalf("clean host: %v", got)
	}
	added := apply(true)
	for _, dst := range strings.Fields(`0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12
		192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24
		203.0.113.0/24 224.0.0.0/3 ` + hostEndpoint) {
		if !slices.Contains(added, "-4 route add throw "+dst+" table 32080 proto 231") {
			t.Fatalf("missing exception for %s", dst)
		}
		routes += "9 " + dst + " table 32080 proto 231\n"
	}
	const last = "-4 rule add pref 32081 from 0.0.0.0 iif lo lookup 32080 proto 231"
	if added[len(added)-1] != last {
		t.Fatalf("activated before exceptions: %v", added)
	}
	t.Setenv("LB_RULES", hostTestRules+`
32080: from all iif lo lookup 254 suppress_prefixlength 0 proto 231
32080: from all iif lo ipproto ipproto-6 sport 22 lookup 254 proto 231
32080: from all iif lo ipproto ipproto-6 dport 22 lookup 254 proto 231
32081: from 172.31.254.250 iif lo lookup 32080 proto 231
32081: from 0.0.0.0 iif lo lookup 32080 proto 231`)
	t.Setenv("LB_ROUTES", routes+"default dev tunbond table 32080 proto 231 scope 253 src 172.31.254.250")
	if got := apply(true); len(got) != 0 {
		t.Fatalf("steady state: %v", got)
	}
	removed := apply(false)
	slices.Reverse(added)
	for i, line := range added {
		added[i] = strings.Replace(line, " add ", " del ", 1)
	}
	if !slices.Equal(added, removed) {
		t.Fatalf("cleanup: %v", removed)
	}
	t.Setenv("LB_ROUTES", routes)
	if got := apply(false); len(got) != len(removed)-1 || strings.Contains(strings.Join(got, "\n"), "dev tunbond") {
		t.Fatalf("cleanup after TUN closed: %v", got)
	}
}

func TestHostRouteFailureBeforeActivation(t *testing.T) {
	changes := hostIPFixture(t)
	t.Setenv("LB_FAIL", "-4 route add throw 10.0.0.0/8 table 32080 proto 231")
	if err := hostRoutes(hostEndpoint, true); err == nil {
		t.Fatal("continued after a missing exception")
	}
	for _, line := range changes() {
		if strings.Contains(line, "rule add") || strings.Contains(line, "default") {
			t.Fatalf("activated incomplete policy: %s", line)
		}
	}
}

func TestHostRouteConflicts(t *testing.T) {
	changes := hostIPFixture(t)
	for _, conflict := range []struct{ rule, route string }{
		{"32080: from all lookup 254", ""},
		{"32081: from all lookup 254", ""},
		{"101: from all lookup 32080", ""},
		{"32081: from all iif br-lan lookup 32080 proto 231", ""},
		{"", "default dev wan0 table 32080 proto 4"},
		{"", "9 192.0.2.9 table 32080 proto 231"},
		{"", "9 10.0.0.0/8 table 32080 proto 231"},
		{"", "9 10.0.0.0/8 table 32080 proto 231 metric 12"},
	} {
		t.Setenv("LB_RULES", hostTestRules+"\n"+conflict.rule)
		t.Setenv("LB_ROUTES", "9 10.0.0.0/8 table 32080 proto 231\n"+conflict.route)
		for _, up := range []bool{true, false} {
			if err := hostRoutes(hostEndpoint, up); err == nil || len(changes()) != 0 {
				t.Fatalf("failed to preserve conflict %+v (up=%v)", conflict, up)
			}
		}
	}
}
