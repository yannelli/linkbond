package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Each path owns its result channel. Replacing a WAN also discards any late reply.
type ispCache struct {
	name    string
	next    time.Time
	pending <-chan string
}

func (c *ispCache) current(ctx context.Context, wan uplink, now time.Time) string {
	select {
	case c.name = <-c.pending:
		c.pending = nil
		c.next = now.Add(time.Hour)
		if c.name == "" {
			c.next = now.Add(15 * time.Minute)
		}
	default:
	}
	if c.pending == nil && !now.Before(c.next) {
		result := make(chan string, 1)
		c.pending = result
		go func() { result <- lookupISP(ctx, wan) }()
	}
	return c.name
}

func lookupISP(ctx context.Context, wan uplink) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipinfo.io/org", nil)
	if err != nil {
		return ""
	}
	transport := http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			// Plain TCP keeps the lookup on this WAN even when MPTCP can use another path.
			return dialWAN(ctx, wan, address, false)
		},
	}
	res, err := transport.RoundTrip(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 257))
	if err != nil || len(data) > 256 {
		return ""
	}
	return ispName(string(data))
}

func ispName(value string) string {
	asn, name, ok := strings.Cut(strings.TrimSpace(value), " ")
	if !ok || !strings.HasPrefix(asn, "AS") || !utf8.ValidString(name) {
		return ""
	}
	if n, err := strconv.ParseUint(asn[2:], 10, 32); err != nil || n == 0 {
		return ""
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return ""
		}
	}
	return strings.TrimSpace(name)
}
