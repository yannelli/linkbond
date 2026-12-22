package main

import "time"

// Receipts count bytes on a single ordered stream. Keep the original sequence
// when moving an unconfirmed packet to another stream so the first copy wins.
type stripeRecord struct {
	end   uint64
	frame *packetFrame
	moved bool // Already resent on another path.
}

type repairWindow struct {
	items       []stripeRecord
	first, used int
}

func (w *repairWindow) pop() {
	w.items[w.first].frame.release()
	w.items[w.first] = stripeRecord{}
	w.first = (w.first + 1) % len(w.items)
	w.used--
}

func (w *repairWindow) clear() {
	for w.used > 0 {
		w.pop()
	}
}

// A fast path can have several thousand packets in flight. Keep all of
// them so a failed path loses nothing the other path can still deliver.
const repairLimit = 8192

func (w *repairWindow) remember(end uint64, frame *packetFrame) {
	if w.used == len(w.items) {
		if len(w.items) == repairLimit {
			w.pop()
		} else {
			items := make([]stripeRecord, max(512, 2*len(w.items)))
			for i := range w.used {
				items[i] = w.items[(w.first+i)%len(w.items)]
			}
			w.items, w.first = items, 0
		}
	}
	w.items[(w.first+w.used)%len(w.items)] = stripeRecord{end: end, frame: frame}
	w.used++
}

func (w *repairWindow) confirm(received uint64) {
	for w.used > 0 && w.items[w.first].end <= received {
		w.pop()
	}
}

func (l *lane) stuck(now time.Time) bool {
	if l.assigned == l.acked || l.progressAt.IsZero() {
		return false
	}
	rtt := time.Duration(l.stats.rtt.Load())
	limit := max(60*time.Millisecond, 2*rtt+20*time.Millisecond)
	if l.assigned-l.acked < receiptBytes && !l.partialReceipts.Load() {
		// Older v3 peers report partial receipt blocks on the next heartbeat.
		limit = max(limit, time.Second+rtt)
	}
	return now.Sub(l.progressAt) > limit
}

const progressInterval = 20 * time.Millisecond

// One timer per active bond keeps retries independent of blocked writers.
// Start it under b.mu so the last idle tick cannot miss a new stripe.
func (b *bond) watchProgress() {
	if b.progress == nil {
		b.progress = time.AfterFunc(progressInterval, func() { b.checkProgress(time.Now()) })
	}
}

func (b *bond) checkProgress(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	active := false
	for _, l := range b.lanes {
		if l.receiptDue {
			l.notifyReceipt()
			l.receiptDue = false
			active = true
		}
		outstanding := l.watch(now)
		if l.pending.used > 0 && (l.kernel.stalled || l.stuck(now)) {
			b.repair(l, now)
		}
		if l.kernel.stalled {
			b.replay(l, now)
		}
		active = active || l.pending.used > 0 || outstanding
	}
	if b.progress != nil {
		if active {
			b.progress.Reset(progressInterval)
		} else {
			b.progress = nil
		}
	}
}

// A delayed receipt can arrive before the next probe reflects a slowdown.
// Rest a stalled path for a quarter second, and twice as long, up to two
// seconds, each time it stalls again within ten seconds.
func (l *lane) rest(now time.Time) {
	if now.After(l.resumeAt) {
		if now.Sub(l.repairedAt) > 10*time.Second {
			l.penalty = 0
		}
		l.penalty = min(2*time.Second, max(250*time.Millisecond, 2*l.penalty))
		l.repairedAt = now
	}
	l.resumeAt = now.Add(l.penalty)
}

// Called under b.mu. Never wait for space or put a repair back in the retry window.
func (b *bond) repair(from *lane, now time.Time) {
	if from.pending.used == 0 {
		return
	}
	if now.Sub(from.progressAt) > 2*time.Second {
		from.pending.clear()
		return
	}
	var target *lane
	through := b.trafficTier(now)
	for _, l := range b.lanes {
		if l == from || l.stats.tier > through || !l.available(now) || len(l.queue) == cap(l.queue) {
			continue
		}
		if target == nil || l.stats.tier < target.stats.tier ||
			(l.stats.tier == target.stats.tier && l.stats.rtt.Load() < target.stats.rtt.Load()) {
			target = l
		}
	}
	if target == nil {
		return
	}
	b.wakeSender()
	from.rest(now)
	w := &from.pending
	// Low-rate flows first, so they do not wait behind a transfer's backlog.
	for i := 0; i < w.used; i++ {
		record := &w.items[(w.first+i)%len(w.items)]
		if !record.frame.thin || record.moved {
			continue
		}
		select {
		case target.queue <- record.frame.retain():
			target.account(record.frame, now)
			record.moved = true
		default:
			record.frame.release()
			return
		}
	}
	// A failed fast path can have hundreds of packets in flight. Feed
	// a paced survivor one progress interval at a time so new flows and
	// their replies can still enter its queue between repair batches.
	limit := cap(target.queue)
	if target.udp.carrying() && from.udp != nil && b.lanes[from.udp.id] == from {
		limit = min(limit, max(16, int(target.udp.perMS.Load()*uint64(progressInterval/time.Millisecond)/datagramMTU)))
	}
	for w.used > 0 {
		if record := w.items[w.first]; !record.moved {
			if len(target.queue) >= limit {
				return
			}
			select {
			case target.queue <- record.frame.retain():
				target.account(record.frame, now)
			default:
				record.frame.release()
				return
			}
		}
		w.pop()
	}
}

// Copies sent on one path only, kept for a second in case it stalls.
type copyRing struct {
	items [256]struct {
		frame *packetFrame
		at    time.Time
	}
	next int
}

func (r *copyRing) add(frame *packetFrame, now time.Time) {
	slot := &r.items[r.next%len(r.items)]
	if slot.frame != nil {
		slot.frame.release()
	}
	slot.frame, slot.at = frame, now
	r.next++
}

func (r *copyRing) clear() {
	for i := range r.items {
		if r.items[i].frame != nil {
			r.items[i].frame.release()
			r.items[i].frame = nil
		}
	}
}

// Called under b.mu when a path stalls or closes. The receiver drops any
// copy that did arrive.
func (b *bond) replay(from *lane, now time.Time) {
	r := &from.recent
	through := b.trafficTier(now)
	for i := range r.items {
		slot := &r.items[(r.next+i)%len(r.items)]
		if slot.frame == nil {
			continue
		}
		if now.Sub(slot.at) < time.Second {
			for _, l := range b.lanes {
				if l == from || l.stats.tier > through {
					continue
				}
				select {
				case l.queue <- slot.frame.retain():
				default:
					slot.frame.release()
				}
			}
		}
		slot.frame.release()
		slot.frame = nil
	}
}
