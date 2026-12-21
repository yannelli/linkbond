package main

import (
	"encoding/binary"
	"syscall"
	"time"
	"unsafe"
)

// Offsets in struct tcp_info, stable since Linux 4.10.
const (
	tcpiBackoff      = 4
	tcpiUnacked      = 24
	tcpiRTT          = 68
	tcpiTotalRetrans = 100
	tcpiBytesAcked   = 120
	tcpiSegsOut      = 136
	tcpiMinRTT       = 148
	tcpiDeliveryRate = 160
	tcpiSize         = 168
)

// Read the kernel's view of a path's TCP connection. The kernel sees every
// acknowledgment, so it notices a stall before the tunnel's own receipts do.
func kernelState(raw syscall.RawConn) (state kernelInfo, ok bool) {
	var buf [232]byte
	size := uint32(len(buf))
	err := raw.Control(func(fd uintptr) {
		_, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP, syscall.TCP_INFO,
			uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size)), 0)
		ok = errno == 0
	})
	if err != nil || !ok || size < tcpiSize {
		return state, false
	}
	le := binary.NativeEndian
	return kernelInfo{
		unacked: le.Uint32(buf[tcpiUnacked:]),
		acked:   le.Uint64(buf[tcpiBytesAcked:]),
		retrans: le.Uint32(buf[tcpiTotalRetrans:]),
		sent:    le.Uint32(buf[tcpiSegsOut:]),
		backoff: buf[tcpiBackoff],
		rtt:     time.Duration(le.Uint32(buf[tcpiRTT:])) * time.Microsecond,
		minRTT:  time.Duration(le.Uint32(buf[tcpiMinRTT:])) * time.Microsecond,
		rate:    le.Uint64(buf[tcpiDeliveryRate:]),
	}, true
}
