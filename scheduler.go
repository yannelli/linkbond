package main

import (
	"errors"
	"net"
	"time"
)

// Estimate the tunnel's delivery rate in each direction from acknowledgments.
// Ignore quiet intervals between transfers rather than treating them as congestion.
type deliveryRate struct {
	start time.Time
	bytes uint64
	perMS uint64
}

func (r *deliveryRate) observe(now time.Time, delivered uint64) {
	elapsed := now.Sub(r.start)
	if elapsed > 250*time.Millisecond {
		r.start, r.bytes = now, 0
		return
	}
	r.bytes += delivered
	if elapsed < 32*time.Millisecond || r.bytes < receiptBytes {
		return
	}
	sample := r.bytes / uint64(elapsed.Milliseconds())
	if sample > r.perMS {
		r.perMS = sample
	} else {
		r.perMS = (7*r.perMS + sample) / 8
	}
	r.start, r.bytes = now, 0
}

// The low bit selects the mode. Later requests supersede delayed probes from
// other paths, even when the user toggles twice in one round trip.
func (b *bond) requestMode(bonded bool) (active, pending bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if (b.requested&1 != 0) != bonded {
		b.requested++
	}
	return b.active&1 != 0, b.active != b.requested
}

func (b *bond) feedback(id uint32, l *lane, version, received uint64) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lanes[id] != l {
		return 0, net.ErrClosed
	}
	if received > l.assigned {
		return 0, errors.New("invalid delivery receipt")
	}
	now := time.Now()
	if received > l.acked {
		b.rate.observe(now, received-l.acked)
		l.rate.observe(now, received-l.acked)
		l.pending.confirm(received)
		l.acked = received
		l.progressAt = now
		b.wakeSender()
	} else if now.Sub(l.feedbackAt) > 2*time.Second {
		b.wakeSender()
	}
	rtt := time.Duration(l.stats.rtt.Load())
	if rtt > 0 && (rtt < l.baseRTT || now.Sub(l.baseAt) > 30*time.Second) {
		l.baseRTT, l.baseAt = rtt, now
	}
	l.feedbackAt = now
	if b.server {
		b.active = max(b.active, version)
	} else if version == b.requested {
		b.active = version
	}
	return b.active, nil
}

func (b *bond) wakeSender() {
	select {
	case b.space <- struct{}{}:
	default:
	}
}

// Estimate when a packet can arrive. Bytes already in flight for one base
// RTT are normal; only the excess adds queueing delay. Bound that queue even
// if the kernel socket would accept several seconds of additional traffic.
func (b *bond) choosePath(now time.Time) *lane {
	var best *lane
	var lowest uint64
	var slowest time.Duration
	var ready bool
	fastest := 6 * time.Second
	for _, l := range b.lanes {
		if !now.Before(l.resumeAt) && now.Sub(l.feedbackAt) <= 2*time.Second && !l.stuck(now) {
			ready = true
			rtt := l.delay()
			fastest, slowest = min(fastest, rtt), max(slowest, rtt)
		}
	}
	for _, l := range b.lanes {
		if len(l.queue) == cap(l.queue) || now.Sub(l.feedbackAt) > 2*time.Second || l.stuck(now) {
			continue
		}
		rtt := l.delay()
		if ready && (now.Before(l.resumeAt) || rtt-fastest > reorderWait) {
			continue
		}
		ms := uint64(rtt / time.Millisecond)
		flight := l.assigned - l.acked
		rate := l.rate.perMS
		if rate == 0 {
			rate = b.rate.perMS
		}
		// Allow the shortest path to get ahead by part of the propagation
		// difference, with room for two outstanding receipt blocks.
		lead := uint64(min(32*time.Millisecond, max(0, slowest-rtt)/2) / time.Millisecond)
		limit := max(128<<10, max(l.rate.perMS, 1024)*(ms+lead+8)+2*receiptBytes)
		if rtt == fastest && l.acked < 4*receiptBytes {
			limit = max(limit, 256<<10)
		}
		if flight >= limit {
			continue
		}
		if rate == 0 && l.baseRTT > 0 {
			rate = receiptBytes / 2
		}
		travel := uint64(rtt / time.Microsecond)
		cost := max(travel, flight*1000/max(rate, receiptBytes/16)) - travel/2
		if best == nil || cost < lowest {
			best, lowest = l, cost
		}
	}
	return best
}

func (l *lane) delay() time.Duration {
	measured := time.Duration(l.stats.rtt.Load())
	if l.baseRTT == 0 || measured > l.baseRTT+reorderWait {
		return measured
	}
	return l.baseRTT
}

func (l *lane) account(frame []byte, now time.Time) {
	if l.assigned == l.acked {
		l.progressAt = now
	}
	l.assigned += uint64(len(frame) - header)
}

// Called with b.mu held by the TUN reader. Release it while waiting
// for a writer or a recovered path, but never send into a replacement session.
func (b *bond) stripe(frame []byte) {
	now := time.Now()
	l := b.choosePath(now)
	if l == nil {
		peer := b.peer
		timer := time.NewTimer(1250 * time.Millisecond)
		defer timer.Stop()
		for l == nil {
			b.mu.Unlock()
			select {
			case <-b.space:
				b.mu.Lock()
				if b.peer != peer {
					return
				}
				now = time.Now()
				l = b.choosePath(now)
			case <-timer.C:
				b.mu.Lock()
				if b.peer == peer {
					b.sequence--
					for _, p := range b.lanes {
						p.stats.drops.Add(1)
					}
				}
				return
			}
		}
	}
	order.PutUint16(frame, dataStriped|uint16(len(frame)-header))
	l.queue <- frame
	l.account(frame, now)
	if len(b.lanes) > 1 {
		l.pending.remember(l.assigned, frame)
	}
}
