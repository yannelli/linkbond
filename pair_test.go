package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPairOneDevice(t *testing.T) {
	server, client := t.TempDir(), t.TempDir()
	s, err := localIdentity(server)
	if err != nil {
		t.Fatal(err)
	}
	c, err := localIdentity(client)
	if err != nil {
		t.Fatal(err)
	}
	invite := newInvitation(netip.MustParseAddr("192.0.2.15"), s)
	if got, err := parseCode(invite.code()); err != nil || got != invite {
		t.Fatalf("invitation round trip: %v", err)
	}
	for _, code := range []string{"", invite.code()[1:], "LB1-" + strings.Repeat("A", 48), invite.code() + "X"} {
		if _, err := parseCode(code); err == nil {
			t.Error("accepted an invalid code")
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- acceptPair(ctx, listener, s, invite, func(peer []byte) error {
			return writeAtomic(filepath.Join(server, "peer.pem"), peer, 0644)
		})
	}()
	badPin, badSecret := invite, invite
	badPin.pin[0] ^= 1
	badSecret.secret[0] ^= 1
	for _, invalid := range []invitation{badPin, badSecret} {
		if _, err := redeem(ctx, addr, invalid, c); err == nil || exists(filepath.Join(server, "peer.pem")) {
			t.Fatal("accepted an incorrect invitation")
		}
	}
	peer, err := redeem(ctx, addr, invite, c)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = redeem(ctx, addr, invite, c); err == nil {
		t.Fatal("code was reusable")
	}
	if err = writeAtomic(filepath.Join(client, "peer.pem"), peer, 0644); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ dir, other string }{{server, client}, {client, server}} {
		got, err := os.ReadFile(filepath.Join(test.dir, "peer.pem"))
		want, readErr := os.ReadFile(filepath.Join(test.other, "local.pem"))
		if err != nil || readErr != nil || !bytes.Equal(got, want) || bytes.Contains(got, []byte("PRIVATE KEY")) {
			t.Fatal("unexpected peer certificate")
		}
	}
	serverTLS, err := identity(server, "peer.pem", true)
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := identity(client, "peer.pem", false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() { done <- tls.Server(a, serverTLS).HandshakeContext(ctx) }()
	if err := tls.Client(b, clientTLS).HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestExpiredPairing(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err = acceptPair(ctx, ln, tls.Certificate{}, invitation{}, func([]byte) error {
		t.Fatal("paired after timeout")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPairingPreservesExistingIdentity(t *testing.T) {
	dir := t.TempDir()
	cert, err := localIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	code := newInvitation(netip.MustParseAddr("192.0.2.17"), cert).code()
	for name, data := range map[string]string{"peer.pem": "saved certificate", "label": "Home\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Office", "../hidden", "a\nb"} {
		if _, err := pairClient(context.Background(), dir, code, name); err == nil {
			t.Error("expected rejection")
		}
	}
	again, err := localIdentity(dir)
	peer, readErr := os.ReadFile(filepath.Join(dir, "peer.pem"))
	if err != nil || readErr != nil || !bytes.Equal(cert.Certificate[0], again.Certificate[0]) || string(peer) != "saved certificate" {
		t.Fatal("existing identity was changed")
	}
}
