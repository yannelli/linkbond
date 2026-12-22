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
	start     time.Time
	bytes     uint64
	perMS     uint64
	pressedAt time.Time
}

// A sample taken while the sender had less to send than the path allowed
// says nothing about the path's limit, so it can raise the estimate but not
// lower it until five seconds pass without full demand. Reports whether it
// completed a sample.
func (r *deliveryRate) observe(now time.Time, delivered uint64, pressed bool) bool {
	elapsed := now.Sub(r.start)
	if elapsed > 250*time.Millisecond {
		r.start, r.bytes = now, 0
		return false
	}
	r.bytes += delivered
	if elapsed < 32*time.Millisecond || r.bytes < receiptBytes {
		return false
	}
	sample := r.bytes / uint64(elapsed.Milliseconds())
	if pressed {
		r.pressedAt = now
	}
	if sample > r.perMS {
		r.perMS = sample
	} else if pressed || now.Sub(r.pressedAt) > 5*time.Second {
		r.perMS = (7*r.perMS + sample) / 8
	}
	r.start, r.bytes = now, 0
	return true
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
	// A linkbond/5 path also confirms bytes from UDP acknowledgments, so
	// a receipt counts only what it adds.
	if received > l.receipted {
		added := received - l.receipted
		b.rate.observe(now, added, true)
		b.target.Store(int64(b.queueTarget()))
		if l.rate.observe(now, added, l.pressed) {
			l.pressed = false
		}
		l.acked = min(l.assigned, l.acked+added)
		l.receipted = received
		l.pending.confirm(l.acked)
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

func (b *bond) setGapWait() {
	b.mu.Lock()
	defer b.mu.Unlock()
	var fastest, slowest time.Duration
	for _, l := range b.lanes {
		if rtt := l.delay(); rtt > 0 {
			if fastest == 0 || rtt < fastest {
				fastest = rtt
			}
			slowest = max(slowest, rtt)
		}
	}
	b.gapWait.Store(int64(gapWait(fastest, slowest)))
	// CoDel's interval should cover a round trip through the queue it manages.
	b.interval.Store(int64(max(codelInterval, 2*slowest)))
}

func (b *bond) wakeSender() {
	select {
	case b.space <- struct{}{}:
	default:
	}
}

// Called with b.mu held when the client sends a probe or the server receives one.
func (l *lane) probed(now time.Time) {
	if !l.probedAt.IsZero() {
		gap := now.Sub(l.probedAt)
		l.every, l.lastGap = max(gap, l.lastGap), gap
	}
	l.probedAt = now
}

// Feedback arrives at least once per probe interval on a working path.
// Allow two intervals and a sudden 250 ms of extra delay.
func (l *lane) patience() time.Duration {
	if l.every == 0 {
		return 2 * time.Second
	}
	return min(2*time.Second, max(650*time.Millisecond, 2*l.every+250*time.Millisecond))
}

// A packet that arrives behind a later one on the same path is a retry of
// data stranded elsewhere. Until the other paths answer again, assume the
// peer cannot hear them either, so replies do not wait for a second stall.
func (b *bond) doubtOthers(l *lane) {
	now := time.Now()
	for _, other := range b.lanes {
		if other != l {
			other.doubtAt = now
		}
	}
}

// Reports a path that has been quiet well past its liveness window.
func (b *bond) silent(id uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.lanes[id]
	if l == nil || l.feedbackAt.IsZero() {
		return false
	}
	return time.Since(l.feedbackAt) > l.patience()+500*time.Millisecond || (l.kernel.stalled && time.Since(l.kernel.movedAt) > time.Second)
}

func (l *lane) available(now time.Time) bool {
	return now.Sub(l.feedbackAt) <= l.patience() && !l.feedbackAt.Before(l.doubtAt) && !l.kernel.stalled && !l.stuck(now)
}

// A full queue or growing delay can admit Secondary, never Backup. Count
// bytes in excess of a normal round trip, not a slow link's propagation time.
func (l *lane) congested(now time.Time) bool {
	if l.losing(now) {
		return true
	}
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
		if l.stats.tier == backup || !l.available(now) || l.failing(now) {
			continue
		}
		if l.stats.tier == primary && !l.congested(now) {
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
			if !l.available(now) {
				return nil
			}
			if len(l.queue) == cap(l.queue) || !l.hasCredit(l.delay(), 0, !now.Before(l.resumeAt), false) {
				l.pressed = true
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
		if l.stats.tier > through || !l.available(now) {
			continue
		}
		rtt := l.delay()
		if ready && (now.Before(l.resumeAt) || rtt-fastest > reorderWait) {
			continue
		}
		lead := min(reorderWait, max(0, slowest-rtt)) / 2
		rate := l.rate.perMS
		limited := rtt-fastest > progressInterval || (rate > 0 && 2*rate < peak)
		if len(l.queue) == cap(l.queue) || !l.hasCredit(rtt, lead, rtt == fastest, limited) {
			l.pressed = true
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
	if l.udp.carrying() { // linkbond/5: the UDP flow's congestion control sets the limit, above the same floors.
		floor := uint64(128 << 10)
		if limited {
			floor = 2 * receiptBytes
		}
		return l.assigned-l.acked < max(floor, l.udp.credit(lead))
	}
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

// Called with b.mu held. With wait, release it while waiting for a writer or
// a recovered path, but never send into a replacement session. The packet
// gets its sequence only once a path takes it, so a low-rate flow can pass
// a waiting transfer.
func (b *bond) stripe(frame *packetFrame, wait bool) bool {
	now := time.Now()
	l := b.choosePath(now)
	// A repair batch consumes credit before the next receipt. Let a
	// low-rate flow use a free queue slot on a paced link meanwhile.
	if l == nil && frame.thin {
		through := b.trafficTier(now)
		for _, other := range b.lanes {
			if other.stats.tier <= through && other.udp.carrying() && other.available(now) && len(other.queue) < cap(other.queue)/2 &&
				(l == nil || other.delay() < l.delay()) {
				l = other
			}
		}
	}
	if l == nil {
		if !wait {
			return false
		}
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
					return true
				}
				now = time.Now()
				l = b.choosePath(now)
			case <-timer.C:
				frame.release()
				b.mu.Lock()
				if b.peer == peer {
					for _, p := range b.lanes {
						p.stats.drops.Add(1)
					}
				}
				return true
			}
		}
	}
	b.sequence++
	order.PutUint64(frame.buf[2:], b.sequence)
	order.PutUint16(frame.buf[:], dataStriped|uint16(frame.n))
	l.account(frame, now)
	if len(b.lanes) > 1 {
		l.pending.remember(l.assigned, frame.retain())
		if frame.thin {
			b.copyThin(frame, l, now)
		}
	}
	l.queue <- frame
	return true
}

// A low-rate flow costs little to send twice, and then it does not wait
// for anyone to notice a stalled path. The receiver keeps the first copy.
func (b *bond) copyThin(frame *packetFrame, first *lane, now time.Time) {
	through := b.trafficTier(now)
	var second *lane
	for _, l := range b.lanes {
		if l == first || l.stats.tier > through || len(l.queue) == cap(l.queue) || !l.available(now) {
			continue
		}
		if second == nil || l.delay() < second.delay() {
			second = l
		}
	}
	if second != nil {
		second.account(frame, now)
		second.queue <- frame.retain()
	}
}
