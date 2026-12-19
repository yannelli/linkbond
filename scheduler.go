package main

import (
	"errors"
	"net"
	"time"
)

type linkTier byte

const (
	primary linkTier = iota
	secondary
	backup
)

var errPriorityServer = errors.New("Upgrade the LinkBond server to 1.5 or later for Secondary and Backup.")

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

func (l *lane) available(now time.Time) bool {
	return now.Sub(l.feedbackAt) <= 2*time.Second && !l.stuck(now)
}

// A full queue or growing delay can admit Secondary, never Backup. Count
// bytes in excess of a normal round trip, not a slow link's propagation time.
func (l *lane) congested() bool {
	rtt := time.Duration(l.stats.rtt.Load())
	if queued := len(l.queue); queued > 0 && queued*2 >= cap(l.queue) {
		return true
	}
	if l.baseRTT > 0 && rtt > l.baseRTT+max(30*time.Millisecond, l.baseRTT/2) {
		return true
	}
	budget := max(l.rate.perMS, 1024) * (uint64(l.delay()/time.Millisecond) + 8)
	return l.assigned-l.acked >= max(2*receiptBytes, budget)
}

// Both endpoints apply this policy independently to their outgoing traffic.
func (b *bond) trafficTier(now time.Time) linkTier {
	through := backup
	for _, l := range b.lanes {
		if l.stats.tier == backup || !l.available(now) {
			continue
		}
		if l.stats.tier == primary && !l.congested() {
			return primary
		}
		through = secondary
	}
	return through
}

// Estimate when a packet can arrive. Bytes already in flight for one base
// RTT are normal; only the excess adds queueing delay. Bound that queue even
// if the kernel socket would accept several seconds of additional traffic.
func (b *bond) choosePath(now time.Time) *lane {
	if len(b.lanes) == 1 {
		for _, l := range b.lanes {
			if len(l.queue) == cap(l.queue) || !l.available(now) || !l.hasCredit(l.delay(), 0, !now.Before(l.resumeAt), false) {
				return nil
			}
			return l
		}
	}
	var best *lane
	var lowest uint64
	var peak uint64
	var slowest time.Duration
	var ready bool
	fastest := 6 * time.Second
	through := b.trafficTier(now)
	for _, l := range b.lanes {
		if l.stats.tier <= through && !now.Before(l.resumeAt) && l.available(now) {
			ready = true
			peak = max(peak, l.rate.perMS)
			rtt := l.delay()
			fastest, slowest = min(fastest, rtt), max(slowest, rtt)
		}
	}
	for _, l := range b.lanes {
		if l.stats.tier > through || len(l.queue) == cap(l.queue) || !l.available(now) {
			continue
		}
		rtt := l.delay()
		if ready && (now.Before(l.resumeAt) || rtt-fastest > reorderWait) {
			continue
		}
		lead := min(reorderWait, max(0, slowest-rtt)) / 2
		rate := l.rate.perMS
		limited := rtt-fastest > progressInterval || (rate > 0 && 2*rate < peak)
		if !l.hasCredit(rtt, lead, rtt == fastest, limited) {
			continue
		}
		flight := l.assigned - l.acked
		if rate == 0 {
			rate = b.rate.perMS
		}
		if rate == 0 && l.baseRTT > 0 {
			rate = receiptBytes / 2
		}
		if rate == 0 {
			rate = receiptBytes / 16
		}
		travel := uint64(rtt / time.Microsecond)
		load := flight * 1000 / rate
		// A partially used path has room for more packets. Treating all
		// loads below one RTT alike can leave a second WAN idle.
		cost := max(travel, load) - travel/2
		if load < travel && peak*uint64(fastest/time.Millisecond) > 256<<10 {
			cost = (travel + load) / 4
		}
		if best == nil || cost < lowest {
			best, lowest = l, cost
		}
	}
	return best
}

func (l *lane) hasCredit(rtt, lead time.Duration, fastest, limited bool) bool {
	ms := uint64(rtt/time.Millisecond + lead/time.Millisecond)
	limit := max(128<<10, max(l.rate.perMS, 1024)*(ms+8)+2*receiptBytes)
	if limited {
		// A fixed queue floor on a slow path can hold up the faster path for several RTTs.
		limit = max(2*receiptBytes, l.rate.perMS*ms+receiptBytes)
	} else if fastest && l.acked < 4*receiptBytes {
		limit = max(limit, 256<<10)
	}
	// Leave room to grow on paths where a single receipt is a small
	// fraction of a full round trip of data.
	flight := l.rate.perMS * uint64(rtt/time.Millisecond)
	if flight > 256<<10 {
		limit = max(limit, flight+min(flight/2, 512<<10))
	}
	return l.assigned-l.acked < limit
}

func (l *lane) delay() time.Duration {
	measured := time.Duration(l.stats.rtt.Load())
	if l.baseRTT == 0 || measured > l.baseRTT+reorderWait {
		return measured
	}
	return l.baseRTT
}

func (l *lane) account(frame *packetFrame, now time.Time) {
	if l.assigned == l.acked {
		l.progressAt = now
	}
	l.assigned += uint64(frame.n)
}

// Called with b.mu held by the TUN reader. Release it while waiting
// for a writer or a recovered path, but never send into a replacement session.
func (b *bond) stripe(frame *packetFrame) {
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
					frame.release()
					return
				}
				now = time.Now()
				l = b.choosePath(now)
			case <-timer.C:
				frame.release()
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
	order.PutUint16(frame.buf[:], dataStriped|uint16(frame.n))
	l.account(frame, now)
	if len(b.lanes) > 1 {
		l.pending.remember(l.assigned, frame.retain())
	}
	l.queue <- frame
}
