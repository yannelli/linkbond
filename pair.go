package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const pairProtocol = "linkbond/pair/1"
const port = "65461"

type invitation struct {
	address netip.Addr
	pin     [16]byte
	secret  [16]byte
}

func newInvitation(ip netip.Addr, cert tls.Certificate) invitation {
	hash := sha256.Sum256(cert.Certificate[0])
	i := invitation{address: ip, pin: [16]byte(hash[:16])}
	rand.Read(i.secret[:])
	return i
}

func (i invitation) code() string {
	data := append(i.address.AsSlice(), i.pin[:]...)
	return "LB1-" + base64.RawURLEncoding.EncodeToString(append(data, i.secret[:]...))
}

func parseCode(code string) (invitation, error) {
	invalid := errors.New("Paste the entire code from the server, starting with LB1-.")
	code = strings.TrimSpace(code)
	if len(code) != 52 || !strings.HasPrefix(code, "LB1-") {
		return invitation{}, invalid
	}
	data, err := base64.RawURLEncoding.DecodeString(code[4:])
	if err != nil || len(data) != 36 {
		return invitation{}, invalid
	}
	ip := netip.AddrFrom4([4]byte(data[:4]))
	if !validEndpoint(ip) {
		return invitation{}, invalid
	}
	return invitation{ip, [16]byte(data[4:20]), [16]byte(data[20:])}, nil
}

func validEndpoint(ip netip.Addr) bool {
	return ip.Is4() && ip.IsGlobalUnicast() && ip.As4()[0] != 0 && ip.As4()[0] < 224
}

func localIdentity(dir string) (tls.Certificate, error) {
	local, key := filepath.Join(dir, "local.pem"), filepath.Join(dir, "key.pem")
	_, certErr := os.Stat(local)
	_, keyErr := os.Stat(key)
	if errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist) {
		if err := generate(dir); err != nil {
			return tls.Certificate{}, err
		}
	}
	return tls.LoadX509KeyPair(local, key)
}

func pairingTLS(cert tls.Certificate, serverPin *[16]byte) *tls.Config {
	config := &tls.Config{
		Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13,
		NextProtos: []string{pairProtocol}, SessionTicketsDisabled: true,
	}
	usage := x509.ExtKeyUsageClientAuth
	if serverPin == nil {
		config.ClientAuth = tls.RequireAnyClientCert
	} else {
		// The invitation pins the self-signed certificate before the client sends its secret.
		config.InsecureSkipVerify = true
		usage = x509.ExtKeyUsageServerAuth
	}
	config.VerifyConnection = func(s tls.ConnectionState) error {
		if s.NegotiatedProtocol != pairProtocol || len(s.PeerCertificates) != 1 {
			return errors.New("expected a LinkBond pairing session")
		}
		peer := s.PeerCertificates[0]
		if serverPin != nil {
			hash := sha256.Sum256(peer.Raw)
			if subtle.ConstantTimeCompare(hash[:16], serverPin[:]) != 1 {
				return errors.New("server fingerprint mismatch")
			}
		}
		if peer.IsCA || peer.PublicKeyAlgorithm != x509.Ed25519 || peer.CheckSignature(peer.SignatureAlgorithm, peer.RawTBSCertificate, peer.Signature) != nil {
			return errors.New("invalid device identity")
		}
		pool := x509.NewCertPool()
		pool.AddCert(peer)
		_, err := peer.Verify(x509.VerifyOptions{Roots: pool, DNSName: "linkbond", KeyUsages: []x509.ExtKeyUsage{usage}})
		return err
	}
	return config
}

func peerPEM(conn *tls.Conn) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: conn.ConnectionState().PeerCertificates[0].Raw})
}

// The listener exists only during setup. Accept one authenticated client, then
// release the same port for the normal mutually authenticated tunnel.
func acceptPair(ctx context.Context, ln net.Listener, cert tls.Certificate, invite invitation, save func([]byte) error) error {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	config := pairingTLS(cert, nil)
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		conn := tls.Server(raw, config)
		conn.SetDeadline(time.Now().Add(6 * time.Second))
		var secret [16]byte
		_, err = io.ReadFull(conn, secret[:])
		if err != nil || subtle.ConstantTimeCompare(secret[:], invite.secret[:]) != 1 || ctx.Err() != nil {
			raw.Close()
			continue
		}
		err = save(peerPEM(conn))
		if err == nil {
			conn.Write([]byte{1})
		}
		conn.Close()
		return err
	}
}

func redeem(ctx context.Context, addr string, invite invitation, cert tls.Certificate) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := tls.Dialer{Config: pairingTLS(cert, &invite.pin)}
	raw, err := d.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, errors.New("Could not verify the server. Keep its setup screen open, check TCP port 65461 and paste a fresh code.")
	}
	conn := raw.(*tls.Conn)
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	var reply [1]byte
	if _, err = conn.Write(invite.secret[:]); err == nil {
		_, err = io.ReadFull(conn, reply[:])
	}
	if err != nil || reply[0] != 1 {
		return nil, errors.New("Pairing was not confirmed. Check the server screen and try again.")
	}
	return peerPEM(conn), nil
}
