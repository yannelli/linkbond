package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

func command(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %.240s", name, err, out)
	}
	return out, nil
}

func openTunnel(server bool) (*os.File, error) {
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	var ifr struct {
		Name  [16]byte
		Flags uint16
		Pad   [22]byte
	}
	copy(ifr.Name[:], tunnel)
	ifr.Flags = syscall.IFF_TUN | syscall.IFF_NO_PI | 0x8000 // IFF_TUN_EXCL: never take over another interface.
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TUNSETIFF, uintptr(unsafe.Pointer(&ifr)))
	if errno != 0 {
		syscall.Close(fd)
		return nil, errno
	}
	f := os.NewFile(uintptr(fd), tunnel)
	local, remote := clientIP, serverIP
	if server {
		local, remote = remote, local
	}
	if _, err = command("ip", "addr", "add", local, "peer", remote, "dev", tunnel); err == nil {
		_, err = command("ip", "link", "set", "dev", tunnel, "mtu", fmt.Sprint(mtu), "up")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Per-connection settings for a path.
//
// The kernel otherwise buffers megabytes of unsent data per connection,
// which hides a full path from the scheduler and adds seconds of delay on a
// slow one. Older multipath sockets reject the option.
//
// The scheduler meters each path by the delivery rate it measures. BBR
// paces to the rate it measures in turn, so the two hold each other at a
// fraction of the link. CUBIC grows until the scheduler's limit applies.
// Reno does too, and every kernel has it.
func tunePath(fd uintptr) {
	const tcpNotsentLowat = 25
	syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotsentLowat, 128<<10)
	if syscall.SetsockoptString(int(fd), syscall.IPPROTO_TCP, syscall.TCP_CONGESTION, "cubic") != nil {
		syscall.SetsockoptString(int(fd), syscall.IPPROTO_TCP, syscall.TCP_CONGESTION, "reno")
	}
}

func dialWAN(ctx context.Context, wan uplink, address string, multipath bool) (net.Conn, error) {
	source, _ := netip.ParseAddr(wan.Source)
	d := net.Dialer{Timeout: 6 * time.Second, LocalAddr: &net.TCPAddr{IP: source.AsSlice()}}
	d.Control = func(_, _ string, raw syscall.RawConn) error {
		var sockErr error
		if err := raw.Control(func(fd uintptr) {
			sockErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, wan.Device)
			tunePath(fd)
		}); err != nil {
			return err
		}
		return sockErr
	}
	if wan.Proxy != "" {
		proxy, err := netip.ParseAddrPort(wan.Proxy)
		if err != nil || !validEndpoint(proxy.Addr()) || proxy.Port() == 0 || proxy.Addr() == source {
			return nil, fmt.Errorf("invalid Auto SOCKS proxy address")
		}
		if wan.Device == "" || !validEndpoint(source) {
			return nil, fmt.Errorf("Auto SOCKS needs a WAN device and IPv4 source")
		}
		conn, err := dialSOCKS(ctx, &d, proxy, address)
		if err != nil {
			return nil, err
		}
		return proxied{conn}, nil
	}
	d.SetMultipathTCP(multipath)
	return d.DialContext(ctx, "tcp4", address)
}
