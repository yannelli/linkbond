package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type speedTransport func(*http.Request) (*http.Response, error)

func (f speedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSpeedMeasurements(t *testing.T) {
	for _, upload := range []bool{false, true} {
		var payload, large atomic.Int64
		var calls atomic.Int32
		ready := make(chan struct{})
		probe := speedTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Scheme != "https" || r.URL.Host != "speed.cloudflare.com" {
				t.Errorf("unexpected target: %s", r.URL)
			}
			var body io.Reader = http.NoBody
			size := r.ContentLength
			if upload {
				if r.Method != "POST" || r.URL.Path != "/__up" {
					return nil, errors.New("unexpected upload request")
				}
				n, err := io.Copy(io.Discard, r.Body)
				r.Body.Close()
				if err != nil || n != size {
					t.Errorf("uploaded %d of %d: %v", n, size, err)
				}
			} else {
				n, err := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
				if r.Method != "GET" || r.URL.Path != "/__down" || err != nil {
					return nil, errors.New("unexpected download request")
				}
				if n > 10_000_000 && n%10_000_000 != 0 {
					t.Errorf("unsupported download size %d", n)
				}
				size = n
				body = io.LimitReader(zeroPayload{}, n)
			}
			// Require four simultaneous measured requests, not just parallel warmups.
			if size != speedWarmup {
				if calls.Add(1) == 4 {
					close(ready)
				}
				select {
				case <-ready:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			}
			if size <= 0 || size > 50_000_000 {
				t.Errorf("unexpected request size %d", size)
			}
			if size > 10_000_000 {
				large.Add(1)
			}
			payload.Add(size)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		rate, err := measureSpeed(ctx, probe, upload)
		cancel()
		if err != nil || rate <= 0 || payload.Load() != 1_000_000_000 || large.Load() < 4 {
			t.Fatalf("upload=%v, rate=%d, payload=%d, large requests=%d: %v", upload, rate, payload.Load(), large.Load(), err)
		}
	}
}

func TestSpeedSharedClock(t *testing.T) {
	samples := [speedStreams]speedSample{
		{234_375_000, 2800 * time.Millisecond}, {234_375_000, 3 * time.Second},
		{234_375_000, 2900 * time.Millisecond}, {234_375_000, 3 * time.Second},
	}
	if rate, err := speedRate(samples); err != nil || rate != 312_500_000 {
		t.Fatalf("expected 2.5 Gbps from four streams, got %d B/s: %v", rate, err)
	}
	samples[2], samples[3] = speedSample{}, speedSample{}
	if rate, err := speedRate(samples); err != nil || rate != 156_250_000 {
		t.Fatalf("expected only completed bytes from two streams, got %d B/s: %v", rate, err)
	}
	samples[0] = speedSample{}
	if _, err := speedRate(samples); err == nil {
		t.Fatal("accepted a single stream")
	}
}

func TestSpeedFailureCancelsOtherTransfers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var started, stopped atomic.Int32
	failed := errors.New("request failed")
	probe := speedTransport(func(r *http.Request) (*http.Response, error) {
		if started.Add(1) == 4 {
			return nil, failed
		}
		<-r.Context().Done()
		stopped.Add(1)
		return nil, r.Context().Err()
	})
	_, err := measureSpeed(ctx, probe, false)
	if err != failed || stopped.Load() != 3 {
		t.Fatalf("stopped %d other transfers: %v", stopped.Load(), err)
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
		err := speedTransfer(t.Context(), probe, false, 8)
		if err == nil || errors.Is(err, errSpeedLimited) != (tc.status == 429) {
			t.Fatalf("unexpected result for %+v: %v", tc, err)
		}
	}
}
