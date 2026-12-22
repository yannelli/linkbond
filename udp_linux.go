package main

import (
	"context"
	"encoding/binary"
	"errors"
	"log"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"unsafe"
)

// A burst at the full rate of a fast path should not overflow the socket.
// SO_RCVBUFFORCE needs CAP_NET_ADMIN, which the service has.
const datagramBuffer = 4 << 20

// Also set Don't Fragment, so a path with a smaller MTU fails the full-size
// probe and keeps its data on TCP instead of sending every datagram in
// fragments.
func sizeBuffers(fd int) {
	if syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUFFORCE, datagramBuffer) != nil {
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, datagramBuffer)
		smallBuffer.Do(func() { log.Print("UDP receive buffer limited by net.core.rmem_max; fast links may drop datagrams") })
	}
	if syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUFFORCE, datagramBuffer) != nil {
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUF, datagramBuffer)
	}
	syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER, syscall.IP_PMTUDISC_DO)
}

var smallBuffer sync.Once

// The server's socket reports the address each datagram was sent to, so a
// reply leaves from that address even on a server with several.
func listenDatagrams(ctx context.Context, address string) (*datagramServer, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if controlErr := raw.Control(func(fd uintptr) {
			sizeBuffers(int(fd))
			err = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_PKTINFO, 1)
		}); controlErr != nil {
			return controlErr
		}
		return err
	}}
	pc, err := lc.ListenPacket(ctx, "udp4", address)
	if err != nil {
		return nil, err
	}
	return newDatagramServer(pc.(*net.UDPConn)), nil
}

// Bind like dialWAN binds the path's TCP connection, so the same route pin applies.
func dialDatagrams(wan uplink, address string) (*net.UDPConn, error) {
	source, err := netip.ParseAddr(wan.Source)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{LocalAddr: &net.UDPAddr{IP: source.AsSlice()}}
	d.Control = func(_, _ string, raw syscall.RawConn) error {
		var err error
		if controlErr := raw.Control(func(fd uintptr) {
			sizeBuffers(int(fd))
			err = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, wan.Device)
		}); controlErr != nil {
			return controlErr
		}
		return err
	}
	conn, err := d.Dial("udp4", address)
	if err != nil {
		return nil, err
	}
	return conn.(*net.UDPConn), nil
}

func cmsgAlign(n int) int {
	const align = int(unsafe.Sizeof(uintptr(0)))
	return (n + align - 1) &^ (align - 1)
}

// The destination address from an IP_PKTINFO message.
func localAddress(oob []byte) netip.Addr {
	for len(oob) >= syscall.SizeofCmsghdr {
		h := (*syscall.Cmsghdr)(unsafe.Pointer(&oob[0]))
		size := int(h.Len)
		if size < syscall.SizeofCmsghdr || size > len(oob) {
			break
		}
		if h.Level == syscall.IPPROTO_IP && h.Type == syscall.IP_PKTINFO && size >= syscall.CmsgLen(syscall.SizeofInet4Pktinfo) {
			return netip.AddrFrom4((*syscall.Inet4Pktinfo)(unsafe.Pointer(&oob[syscall.CmsgLen(0)])).Addr)
		}
		oob = oob[min(len(oob), cmsgAlign(size)):]
	}
	return netip.Addr{}
}

// IP_PKTINFO with the client's destination address as the reply source.
func replyControl(local netip.Addr) []byte {
	if !local.Is4() {
		return nil
	}
	oob := make([]byte, syscall.CmsgSpace(syscall.SizeofInet4Pktinfo))
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&oob[0]))
	h.Level, h.Type = syscall.IPPROTO_IP, syscall.IP_PKTINFO
	h.SetLen(syscall.CmsgLen(syscall.SizeofInet4Pktinfo))
	(*syscall.Inet4Pktinfo)(unsafe.Pointer(&oob[syscall.CmsgLen(0)])).Spec_dst = local.As4()
	return oob
}

func writeDatagram(conn *net.UDPConn, buf []byte, peer *datagramPeer) error {
	_, _, err := conn.WriteMsgUDPAddrPort(buf, peer.oob, peer.addr)
	return err
}

type mmsghdr struct {
	hdr syscall.Msghdr
	n   uint32
}

const batchControl = 64

// Datagrams that move with one system call: recvmmsg, sendmsg with UDP
// segmentation offload (GSO, Linux 4.18) or sendmmsg.
type datagramBatch struct {
	raw     syscall.RawConn
	bufs    [][]byte
	sizes   []int
	peers   []datagramPeer
	msgs    []mmsghdr
	iovs    []syscall.Iovec
	names   []syscall.RawSockaddrInet4
	control []byte
	noGSO   bool // The route refused GSO, as without checksum offload.
	gso     [batchControl]byte
}

const (
	solUDP     = 17
	udpSegment = 103
)

func newDatagramBatch(conn *net.UDPConn, count, size int) *datagramBatch {
	raw, _ := conn.SyscallConn()
	b := &datagramBatch{
		raw: raw, bufs: make([][]byte, count), sizes: make([]int, count), peers: make([]datagramPeer, count),
		msgs: make([]mmsghdr, count), iovs: make([]syscall.Iovec, count),
		names: make([]syscall.RawSockaddrInet4, count), control: make([]byte, count*batchControl),
	}
	for i := range count {
		b.bufs[i] = make([]byte, size)
		b.iovs[i].Base = &b.bufs[i][0]
		b.msgs[i].hdr.Iov = &b.iovs[i]
		b.msgs[i].hdr.Iovlen = 1
	}
	return b
}

func (b *datagramBatch) read() (int, error) {
	for i := range b.msgs {
		h := &b.msgs[i].hdr
		h.Name, h.Namelen = (*byte)(unsafe.Pointer(&b.names[i])), syscall.SizeofSockaddrInet4
		h.Control = &b.control[i*batchControl]
		h.SetControllen(batchControl)
		h.Flags = 0
		b.iovs[i].SetLen(len(b.bufs[i]))
	}
	var n int
	var errno syscall.Errno
	err := b.raw.Read(func(fd uintptr) bool {
		r, _, e := syscall.Syscall6(syscall.SYS_RECVMMSG, fd, uintptr(unsafe.Pointer(&b.msgs[0])), uintptr(len(b.msgs)), syscall.MSG_DONTWAIT, 0, 0)
		if e == syscall.EAGAIN || e == syscall.EINTR {
			return false
		}
		n, errno = int(r), e
		return true
	})
	if err != nil {
		return 0, err
	}
	if errno != 0 {
		return 0, errno
	}
	for i := range n {
		h := &b.msgs[i].hdr
		sa := &b.names[i]
		b.sizes[i] = int(b.msgs[i].n)
		b.peers[i] = datagramPeer{
			addr:  netip.AddrPortFrom(netip.AddrFrom4(sa.Addr), binary.BigEndian.Uint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:])),
			local: localAddress(b.control[i*batchControl : i*batchControl+min(batchControl, int(h.Controllen))]),
		}
	}
	return n, nil
}

// Send the first count buffers. A connected socket takes a nil peer. A
// datagram the kernel refuses, as when a firewall drops it, counts as lost.
func (b *datagramBatch) write(count int, peer *datagramPeer) error {
	for i := range count {
		b.iovs[i].SetLen(b.sizes[i])
	}
	for start := 0; start < count && !b.noGSO; {
		// GSO cuts a run of datagrams of one size; only the last may be shorter.
		end := start + 1
		for end < count && b.sizes[end] <= b.sizes[start] && b.sizes[end-1] == b.sizes[start] {
			end++
		}
		if end-start == 1 {
			if err := b.mmsg(start, end, peer); err != nil {
				return err
			}
		} else if err := b.segment(start, end, peer); err != nil {
			if !errors.Is(err, syscall.EIO) && !errors.Is(err, syscall.EINVAL) {
				return err
			}
			b.noGSO = true
			if err := b.mmsg(start, end, peer); err != nil {
				return err
			}
		}
		start = end
	}
	if b.noGSO {
		return b.mmsg(0, count, peer)
	}
	return nil
}

func (b *datagramBatch) segment(start, end int, peer *datagramPeer) error {
	var msg syscall.Msghdr
	msg.Iov = &b.iovs[start]
	*(*uintptr)(unsafe.Pointer(&msg.Iovlen)) = uintptr(end - start) // size_t on every architecture.
	control := b.gso[:0]
	if peer != nil {
		sa := &b.names[0]
		sa.Family, sa.Addr = syscall.AF_INET, peer.addr.Addr().As4()
		binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], peer.addr.Port())
		msg.Name, msg.Namelen = (*byte)(unsafe.Pointer(sa)), syscall.SizeofSockaddrInet4
		control = append(control, peer.oob...)
	}
	space := syscall.CmsgSpace(2)
	control = control[:len(control)+space]
	h := (*syscall.Cmsghdr)(unsafe.Pointer(&control[len(control)-space]))
	h.Level, h.Type = solUDP, udpSegment
	h.SetLen(syscall.CmsgLen(2))
	binary.NativeEndian.PutUint16(control[len(control)-space+syscall.CmsgLen(0):], uint16(b.sizes[start]))
	msg.Control = &control[0]
	msg.SetControllen(len(control))
	var errno syscall.Errno
	err := b.raw.Write(func(fd uintptr) bool {
		_, _, e := syscall.Syscall(syscall.SYS_SENDMSG, fd, uintptr(unsafe.Pointer(&msg)), syscall.MSG_DONTWAIT)
		if e == syscall.EAGAIN || e == syscall.EINTR {
			return false
		}
		errno = e
		return true
	})
	if err != nil {
		return err
	}
	if errno == syscall.EIO || errno == syscall.EINVAL {
		return errno
	}
	return nil
}

func (b *datagramBatch) mmsg(start, end int, peer *datagramPeer) error {
	for i := start; i < end; i++ {
		h := &b.msgs[i].hdr
		h.Name, h.Namelen, h.Control = nil, 0, nil
		h.SetControllen(0)
		if peer != nil {
			sa := &b.names[i]
			sa.Family, sa.Addr = syscall.AF_INET, peer.addr.Addr().As4()
			binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], peer.addr.Port())
			h.Name, h.Namelen = (*byte)(unsafe.Pointer(sa)), syscall.SizeofSockaddrInet4
			if len(peer.oob) > 0 {
				h.Control = &peer.oob[0]
				h.SetControllen(len(peer.oob))
			}
		}
	}
	for sent := start; sent < end; {
		var n int
		var errno syscall.Errno
		err := b.raw.Write(func(fd uintptr) bool {
			r, _, e := syscall.Syscall6(sysSendmmsg, fd, uintptr(unsafe.Pointer(&b.msgs[sent])), uintptr(end-sent), syscall.MSG_DONTWAIT, 0, 0)
			if e == syscall.EAGAIN || e == syscall.EINTR {
				return false
			}
			n, errno = int(r), e
			return true
		})
		if err != nil {
			return err
		}
		if errno != 0 {
			n = 1
		}
		sent += n
	}
	return nil
}
