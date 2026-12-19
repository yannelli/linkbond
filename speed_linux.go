package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

const speedOrigin = "https://speed.cloudflare.com"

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
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "" {
		return errors.New("unexpected speed test response")
	}
	limit := size
	if upload {
		limit = 4096
	}
	n, err := io.Copy(io.Discard, io.LimitReader(res.Body, limit+1))
	if err != nil || n > limit || (!upload && n != size) {
		return errors.New("unexpected speed test payload")
	}
	return nil
}

func measureSpeed(ctx context.Context, transport http.RoundTripper, upload bool) (int64, error) {
	// Establish TLS before timing a transfer, then aim for a two-second sample.
	if err := speedTransfer(ctx, transport, false, 0); err != nil {
		return 0, err
	}
	var rate int64
	size := int64(100_000)
	for range 3 {
		start := time.Now()
		if err := speedTransfer(ctx, transport, upload, size); err != nil {
			return 0, err
		}
		elapsed := time.Since(start)
		rate = int64(float64(size) / elapsed.Seconds())
		if elapsed >= time.Second {
			break
		}
		size = min(10*size, 2*rate)
	}
	return rate, nil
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
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	transport := &http.Transport{
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialWAN(ctx, uplink{Device: device}, address, false)
		},
	}
	defer transport.CloseIdleConnections()
	rate, err := measureSpeed(ctx, transport, direction == "upload")
	if err != nil {
		return err
	}
	fmt.Println(rate)
	return nil
}
