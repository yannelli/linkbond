package main

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

type speedTransport func(*http.Request) (*http.Response, error)

func (f speedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSpeedMeasurements(t *testing.T) {
	for _, upload := range []bool{false, true} {
		var payload int64
		probe := speedTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Scheme != "https" || r.URL.Host != "speed.cloudflare.com" {
				t.Fatalf("unexpected target: %s", r.URL)
			}
			var body io.Reader = http.NoBody
			if upload && r.URL.RawQuery != "bytes=0" {
				if r.Method != "POST" || r.URL.Path != "/__up" {
					t.Fatalf("unexpected upload: %v", r)
				}
				n, err := io.Copy(io.Discard, r.Body)
				r.Body.Close()
				if err != nil || n != r.ContentLength {
					t.Fatalf("uploaded %d of %d: %v", n, r.ContentLength, err)
				}
				payload += n
			} else {
				n, err := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
				if r.Method != "GET" || r.URL.Path != "/__down" || err != nil {
					t.Fatalf("unexpected download: %v", r)
				}
				body = io.LimitReader(zeroPayload{}, n)
				payload += n
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
		})
		rate, err := measureSpeed(t.Context(), probe, upload)
		if err != nil || rate <= 0 || payload <= 0 || payload > 11_100_000 {
			t.Fatalf("upload=%v, rate=%d, payload=%d: %v", upload, rate, payload, err)
		}
	}
}

func TestSpeedRejectsInvalidSamples(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{{302, "redirect"}, {429, "too many"}, {200, "short"}, {200, "too many bytes"}} {
		probe := speedTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		if err := speedTransfer(t.Context(), probe, false, 8); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
}
