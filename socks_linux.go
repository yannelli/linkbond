package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

var socksLabel = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func dialSOCKS(ctx context.Context, d *net.Dialer, proxy netip.AddrPort, address string) (net.Conn, error) {
	host, rawPort, err := net.SplitHostPort(address)
	port, portErr := strconv.ParseUint(rawPort, 10, 16)
	if err != nil || portErr != nil || port == 0 || len(host) == 0 || len(host) > 255 {
		return nil, errors.New("invalid SOCKS5 destination")
	}
	request := []byte{5, 1, 0}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is4() {
		request = append(request, 1)
		request = append(request, ip.AsSlice()...)
	} else {
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if !socksLabel.MatchString(label) {
				return nil, errors.New("invalid SOCKS5 hostname")
			}
		}
		request = append(request, 3, byte(len(host)))
		request = append(request, host...)
	}
	request = binary.BigEndian.AppendUint16(request, uint16(port))

	ctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	d.SetMultipathTCP(false)
	conn, err := d.DialContext(ctx, "tcp4", proxy.String())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	err = socksConnect(conn, request)
	stop()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func socksConnect(conn net.Conn, request []byte) error {
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var reply [255 + 2]byte
	if _, err := io.ReadFull(conn, reply[:2]); err != nil {
		return err
	}
	if reply[0] != 5 || reply[1] != 0 {
		return errors.New("Auto SOCKS requires SOCKS5 without authentication")
	}
	if _, err := conn.Write(request); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, reply[:4]); err != nil {
		return err
	}
	if reply[0] != 5 || reply[2] != 0 {
		return errors.New("invalid SOCKS5 reply")
	}
	if reply[1] != 0 {
		return fmt.Errorf("SOCKS5 CONNECT failed (status %d)", reply[1])
	}
	// Consume exactly the bound address and port, leaving TLS bytes on the socket.
	var size int
	switch reply[3] {
	case 1:
		size = net.IPv4len
	case 3:
		if _, err := io.ReadFull(conn, reply[:1]); err != nil {
			return err
		}
		if reply[0] == 0 {
			return errors.New("empty SOCKS5 bound name")
		}
		size = int(reply[0])
	case 4:
		size = net.IPv6len
	default:
		return errors.New("invalid SOCKS5 address type")
	}
	_, err := io.ReadFull(conn, reply[:size+2])
	return err
}
