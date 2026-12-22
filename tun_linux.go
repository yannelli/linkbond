package main

import (
	"context"
	"fmt"
	"io"
	"log"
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

type ifreq struct {
	Name  [16]byte
	Flags uint16
	Pad   [22]byte
}

// Without TUNSETOFFLOAD the kernel segments and checksums every packet
// before a read, so virtio-net headers change only what writes can carry.
func createTunnel(flags uint16) (*os.File, error) {
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	var ifr ifreq
	copy(ifr.Name[:], tunnel)
	ifr.Flags = syscall.IFF_TUN | syscall.IFF_NO_PI | 0x8000 | flags // IFF_TUN_EXCL: never take over another interface.
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TUNSETIFF, uintptr(unsafe.Pointer(&ifr)))
	if errno != 0 {
		syscall.Close(fd)
		return nil, errno
	}
	return os.NewFile(uintptr(fd), tunnel), nil
}

func openTunnel(server bool) (*os.File, error) {
	f, err := createTunnel(syscall.IFF_VNET_HDR)
	if err != nil {
		var plainErr error
		if f, plainErr = createTunnel(0); plainErr != nil {
			return nil, plainErr
		}
		log.Print("TUN without virtio-net headers: ", err)
	}
	local, remote, size := clientIP, serverIP, datagramMTU
	if server {
		local, remote, size = remote, local, mtu
	}
	if _, err = command("ip", "addr", "add", local, "peer", remote, "dev", tunnel); err == nil {
		_, err = command("ip", "link", "set", "dev", tunnel, "mtu", fmt.Sprint(size), "up")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Use virtio-net headers when the TUN device carries them, and combine TCP
// segments when the kernel accepts GSO writes.
func (w *tunWriter) setup(tun io.ReadWriter) {
	w.plain = tun
	f, ok := tun.(*os.File)
	if !ok {
		return
	}
	raw, err := f.SyscallConn()
	if err != nil {
		return
	}
	var ifr ifreq
	var errno syscall.Errno
	if raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TUNGETIFF, uintptr(unsafe.Pointer(&ifr)))
	}) != nil || errno != 0 || ifr.Flags&syscall.IFF_VNET_HDR == 0 {
		return
	}
	w.dev, w.merge = &vnetFile{raw: raw}, true
	w.probe()
}

// Two segments from an address that no host accepts as a source, which the
// kernel drops after it has parsed the virtio-net header. Only EINVAL shows
// that it rejects GSO writes (Tailscale's probe); the writer then stops
// combining. Other errors, such as EIO before the link is up, say nothing.
func (w *tunWriter) probe() {
	var segments [2][44]byte
	for i := range segments {
		p := segments[i][:]
		copy(p, []byte{0x45, 0, 0, byte(len(p)), 0, byte(i), 0x40, 0, 0, 6, 0, 0, 0, 0, 0, 0})
		copy(p[16:], routerAddr.AsSlice())
		order.PutUint32(p[24:], uint32(1+4*i))
		p[32], p[33], p[34] = 5<<4, 0x10, 1
		order.PutUint16(p[10:], ^fold(checksum(p[:20], 0)))
		order.PutUint16(p[36:], ^fold(checksum(p[20:], checksum(p[12:20], 6+uint64(len(p)-20)))))
		w.add(p, nil)
	}
	w.flush()
}

type vnetFile struct {
	raw syscall.RawConn
	iov []syscall.Iovec
}

// The kernel treats all iovecs of one writev call on a TUN device as one packet.
func (v *vnetFile) writeVector(parts [][]byte) error {
	v.iov = v.iov[:0]
	for _, p := range parts {
		iov := syscall.Iovec{Base: &p[0]}
		iov.SetLen(len(p))
		v.iov = append(v.iov, iov)
	}
	var errno syscall.Errno
	err := v.raw.Write(func(fd uintptr) bool {
		_, _, errno = syscall.Syscall(syscall.SYS_WRITEV, fd, uintptr(unsafe.Pointer(&v.iov[0])), uintptr(len(v.iov)))
		return errno != syscall.EAGAIN
	})
	if err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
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
