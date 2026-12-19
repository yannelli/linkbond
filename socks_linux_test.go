package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"
)

type socksResult struct {
	conn net.Conn
	err  error
}

func expectSOCKS(t *testing.T, conn net.Conn, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x: %v", got, want, err)
	}
}

func startSOCKS(t *testing.T, ctx context.Context, target string) (*net.TCPConn, <-chan socksResult) {
	t.Helper()
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	deadline := time.Now().Add(3 * time.Second)
	ln.SetDeadline(deadline)
	proxy := netip.MustParseAddrPort(ln.Addr().String())
	done := make(chan socksResult, 1)
	go func() {
		d := net.Dialer{Timeout: 3 * time.Second}
		d.SetMultipathTCP(true)
		conn, err := dialSOCKS(ctx, &d, proxy, target)
		done <- socksResult{conn, err}
	}()
	peer, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	peer.SetDeadline(deadline)
	expectSOCKS(t, peer, []byte{5, 1, 0})
	return peer, done
}

func TestSOCKSConnect(t *testing.T) {
	for _, tc := range []struct {
		target  string
		request []byte
		bound   []byte
	}{
		{"192.0.2.1:443", []byte{1, 192, 0, 2, 1}, []byte{1, 192, 0, 2, 2}},
		{"abc.test:443", []byte("\x03\x08abc.test"), []byte("\x03\x05relay")},
		{"abc.test:443", []byte("\x03\x08abc.test"), append([]byte{4}, net.IPv6loopback...)},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		peer, done := startSOCKS(t, ctx, tc.target)
		peer.Write([]byte{5, 0})
		request := append([]byte{5, 1, 0}, tc.request...)
		expectSOCKS(t, peer, append(request, 1, 187))
		reply := append([]byte{5, 0, 0}, tc.bound...)
		peer.Write(append(reply, 8, 9, 22, 3, 3))
		result := <-done
		cancel()
		if result.err != nil {
			t.Fatal(result.err)
		}
		if mptcp, _ := result.conn.(*net.TCPConn).MultipathTCP(); mptcp {
			t.Fatal("used MPTCP to reach the proxy")
		}
		result.conn.SetReadDeadline(time.Now().Add(time.Second))
		expectSOCKS(t, result.conn, []byte{22, 3, 3})
		result.conn.Close()
	}
}

func TestSOCKSRefusal(t *testing.T) {
	for _, reply := range [][]byte{
		{5, 2}, {4, 0},
		{5, 5, 0, 1, 0, 0, 0, 0, 0, 0},
		{5, 0, 1, 1, 0, 0, 0, 0, 0, 0},
		{5, 0, 0, 2}, {5, 0, 0, 3, 0, 1, 2},
		{5, 0, 0, 1, 192, 0, 2, 2, 1},
	} {
		peer, done := startSOCKS(t, t.Context(), "192.0.2.1:443")
		if len(reply) > 2 {
			peer.Write([]byte{5, 0})
			expectSOCKS(t, peer, []byte{5, 1, 0, 1, 192, 0, 2, 1, 1, 187})
		}
		peer.Write(reply)
		peer.CloseWrite()
		if result := <-done; result.conn != nil || result.err == nil {
			t.Fatalf("accepted invalid reply %x", reply)
		}
	}
}

func TestSOCKSCancellation(t *testing.T) {
	for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		peer, done := startSOCKS(t, ctx, "192.0.2.1:443")
		if want == context.Canceled {
			cancel()
		}
		select {
		case result := <-done:
			if result.conn != nil || !errors.Is(result.err, want) {
				t.Fatalf("got %v, want %v", result.err, want)
			}
		case <-time.After(time.Second):
			t.Fatal("stalled SOCKS5 handshake ignored cancellation")
		}
		cancel()
		if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("proxy connection left open: %v", err)
		}
	}
}

func TestSOCKSInvalidDestination(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := net.Dialer{Timeout: time.Second}
	proxy := netip.MustParseAddrPort("127.0.0.1:1080")
	for _, target := range []string{":443", "a b:443", "[::1]:443", "bad..test:443", "a.test:0", "a.test:65536"} {
		if _, err := dialSOCKS(ctx, &d, proxy, target); err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("attempted a dial with invalid destination %q", target)
		}
	}
}

func TestSOCKSInvalidProxy(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, proxy := range []string{"missing", "proxy.test:1080", "[::1]:1080", "0.0.0.0:1080", "192.0.2.2:0", "192.0.2.1:1080"} {
		wan := uplink{Device: "wan0", Source: "192.0.2.1", Proxy: proxy}
		if _, err := dialWAN(ctx, wan, "192.0.2.3:443", true); err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("attempted a dial with invalid proxy %q", proxy)
		}
	}
}
