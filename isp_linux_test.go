package main

import (
	"context"
	"testing"
	"time"
)

func TestISPName(t *testing.T) {
	if got := ispName("AS64500 Réseau & Partners, Inc.\n"); got != "Réseau & Partners, Inc." {
		t.Fatalf("unexpected provider %q", got)
	}
	for _, raw := range []string{"AS64500", "AS0 None", "ASbad Invalid", "Rate limit", "AS64500 One\nTwo", "AS64500 \x1b[31m", "AS64500 \xff"} {
		if got := ispName(raw); got != "" {
			t.Fatalf("accepted %q as %q", raw, got)
		}
	}
}

func TestISPCache(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // No external requests when testing expiration.
	now := time.Now()
	for _, tc := range []struct {
		name string
		ttl  time.Duration
	}{{"Example Fiber", time.Hour}, {"", 15 * time.Minute}} {
		result := make(chan string, 1)
		c := ispCache{pending: result}
		if c.current(ctx, uplink{}, now) != "" || c.pending != result {
			t.Fatal("started a second request during lookup")
		}
		result <- tc.name
		for _, at := range []time.Time{now, now.Add(tc.ttl - time.Second)} {
			if c.current(ctx, uplink{}, at) != tc.name || c.pending != nil {
				t.Fatal("unexpected result or premature refresh")
			}
		}
		c.current(ctx, uplink{}, now.Add(tc.ttl))
		if c.pending == nil {
			t.Fatal("expired lookup did not refresh")
		}
	}
}
