package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	speedOrigin               = "https://speed.cloudflare.com"
	speedStreams              = 4
	speedWarmup         int64 = 32_000
	speedMaxRequest     int64 = 50_000_000
	speedBytesPerStream int64 = 250_000_000
	speedSampleDuration       = 3 * time.Second
)

var errSpeedLimited = errors.New("speed test rate limited")

type zeroPayload struct{}

func (zeroPayload) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func speedTransfer(ctx context.Context, transport http.RoundTripper, upload bool, size int64) error {
	method, url := http.MethodGet, speedOrigin+"/__down?bytes="+strconv.FormatInt(size, 10)
	var body io.Reader
	if upload {
		method, url = http.MethodPost, speedOrigin+"/__up"
		body = io.LimitReader(zeroPayload{}, size)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return err
	}
	if upload {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	res, err := transport.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return errSpeedLimited
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "" {
		return errors.New("unexpected speed test response")
	}
	limit := size
	if upload {
		limit = 4096
	}
	n, err := io.Copy(io.Discard, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit || (!upload && n != size) {
		return errors.New("unexpected speed test payload")
	}
	return nil
}

type speedSample struct {
	bytes   int64
	elapsed time.Duration
}

func speedRate(samples [speedStreams]speedSample) (int64, error) {
	var total speedSample
	var active int64
	for _, sample := range samples {
		if sample.bytes == 0 {
			continue
		}
		active++
		total.bytes += sample.bytes
		total.elapsed = max(total.elapsed, sample.elapsed)
	}
	if active < 2 || (total.elapsed < speedSampleDuration && total.bytes < active*(speedBytesPerStream-speedWarmup)) {
		return 0, errors.New("speed test stalled")
	}
	return bytesPerSecond(total.bytes, total.elapsed), nil
}

func bytesPerSecond(size int64, elapsed time.Duration) int64 {
	return size * int64(time.Second) / max(1, elapsed.Nanoseconds())
}

func speedStream(ctx context.Context, transport http.RoundTripper, upload bool, clock func() time.Time) (speedSample, error) {
	var sample speedSample
	warmup := time.Now()
	if err := speedTransfer(ctx, transport, upload, speedWarmup); err != nil {
		return sample, err
	}
	rate := bytesPerSecond(speedWarmup, time.Since(warmup))
	start := clock()
	const budget = speedBytesPerStream - speedWarmup
	for time.Since(start) < speedSampleDuration && sample.bytes < budget {
		// Aim for a second per request without waiting for slower streams.
		size := min(max(16_000, rate), speedMaxRequest, budget-sample.bytes)
		// Cloudflare rejects some arbitrary download sizes above 10 MB with HTTP 403.
		const chunk = 10_000_000
		if !upload && size > chunk {
			size -= size % chunk
		}
		before := time.Now()
		if err := speedTransfer(ctx, transport, upload, size); err != nil {
			return sample, err
		}
		rate = bytesPerSecond(size, time.Since(before))
		sample.bytes += size
		sample.elapsed = time.Since(start)
	}
	return sample, nil
}

func measureSpeed(ctx context.Context, transport http.RoundTripper, upload bool) (int64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Start with the first ready connection. One slow handshake must not block the others.
	cutoff := errors.New("speed sample window closed")
	var timer *time.Timer
	clock := sync.OnceValue(func() time.Time {
		timer = time.AfterFunc(speedSampleDuration+time.Second, func() { cancel(cutoff) })
		return time.Now()
	})
	var samples [speedStreams]speedSample
	var wg sync.WaitGroup
	wg.Add(speedStreams)
	for i := range samples {
		go func() {
			defer wg.Done()
			sample, err := speedStream(ctx, transport, upload, clock)
			samples[i] = sample
			if err != nil {
				cancel(err)
			}
		}()
	}
	wg.Wait()
	if timer != nil {
		timer.Stop()
	}
	if err := context.Cause(ctx); err != nil && err != cutoff {
		return 0, err
	}
	return speedRate(samples)
}

func routerSpeed(ctx context.Context, device, direction string) error {
	if device == "" || (direction != "download" && direction != "upload") {
		return errors.New("invalid speed test")
	}
	lock, err := lockSetup()
	if err != nil {
		fmt.Println("busy")
		return nil
	}
	defer lock.Close()
	wan, err := speedUplink(device)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	// HTTP/2 would multiplex requests onto a single TCP connection.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		Protocols:           protocols,
		MaxIdleConnsPerHost: speedStreams,
		MaxConnsPerHost:     speedStreams,
		DisableCompression:  true,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialWAN(ctx, wan, address, false)
		},
	}
	defer transport.CloseIdleConnections()
	rate, err := measureSpeed(ctx, transport, direction == "upload")
	if errors.Is(err, errSpeedLimited) {
		fmt.Println("rate-limited")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Println(rate)
	return nil
}
