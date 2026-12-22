package main

import (
	"net"
	"time"
)

type kernelInfo struct {
	unacked, retrans, sent uint32
	acked                  uint64
	backoff                uint8
	rtt, minRTT            time.Duration
	rate                   uint64
}

// The kernel's acknowledgment state for one path. Protected by bond.mu.
type kernelWatch struct {
	acked         uint64
	movedAt       time.Time // Acknowledged bytes last advanced, or nothing was outstanding.
	stalled       bool
	lossy         bool
	failing       bool // Heavy loss on a UDP path (linkbond/5).
	lossAt        time.Time
	retrans, sent uint32
	minRTT        time.Duration
}

// A connection through a proxy reports on the hop to the proxy, not the WAN.
type proxied struct{ net.Conn }

// Called with b.mu held. Reports whether data is still unacknowledged.
func (l *lane) watch(now time.Time) bool {
	if l.sys == nil {
		return false
	}
	k, ok := kernelState(l.sys)
	if !ok {
		l.sys, l.kernel = nil, kernelWatch{}
		return false
	}
	l.kernel.update(now, k)
	if l.udp.carrying() {
		// linkbond/5: the TCP connection carries only heartbeats, which the
		// peer acknowledges late. UDP acknowledgments show a stall instead.
		l.kernel.stalled, _ = l.udp.stall(now)
		var outstanding bool
		l.kernel.lossy, l.kernel.failing, outstanding = l.udp.health(now)
		return outstanding || k.unacked > 0
	}
	return k.unacked > 0
}

func (w *kernelWatch) update(now time.Time, k kernelInfo) {
	if k.acked != w.acked || k.unacked == 0 {
		w.acked, w.movedAt = k.acked, now
	}
	w.minRTT, w.failing = k.minRTT, false
	// Two round trips cover a delayed acknowledgment and one fast retransmission.
	w.stalled = k.unacked > 0 && now.Sub(w.movedAt) > max(60*time.Millisecond, 2*k.minRTT+20*time.Millisecond)
	if now.Sub(w.lossAt) >= 250*time.Millisecond {
		resent, sent := k.retrans-w.retrans, k.sent-w.sent
		w.lossy = resent >= 2 && resent*50 > sent
		w.retrans, w.sent, w.lossAt = k.retrans, k.sent, now
	}
}

// Retransmitting more than one segment in fifty is loss, not a full queue.
func (l *lane) losing(now time.Time) bool {
	return l.kernel.lossy && now.Sub(l.kernel.lossAt) < 500*time.Millisecond
}

// Heavy loss: the path answers but should not keep the next priority out.
func (l *lane) failing(now time.Time) bool {
	return l.kernel.failing && now.Sub(l.kernel.lossAt) < 500*time.Millisecond
}
