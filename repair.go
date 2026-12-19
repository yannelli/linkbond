package main

import "time"

// Receipts count bytes on a single ordered stream. Keep the original sequence
// when moving an unconfirmed packet to another stream so the first copy wins.
type stripeRecord struct {
	end   uint64
	frame *packetFrame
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

func (w *repairWindow) remember(end uint64, frame *packetFrame) {
	if w.items == nil {
		w.items = make([]stripeRecord, 512)
	}
	if w.used == len(w.items) {
		w.pop()
	}
	w.items[(w.first+w.used)%len(w.items)] = stripeRecord{end, frame}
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
		if l.pending.used > 0 && l.stuck(now) {
			b.repair(l, now)
		}
		active = active || l.pending.used > 0
	}
	if b.progress != nil {
		if active {
			b.progress.Reset(progressInterval)
		} else {
			b.progress = nil
		}
	}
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
	w := &from.pending
	for w.used > 0 {
		frame := w.items[w.first].frame
		select {
		case target.queue <- frame.retain():
			// A delayed receipt can arrive before the next probe reflects the slowdown.
			from.resumeAt = now.Add(2 * time.Second)
			target.account(frame, now)
			w.pop()
		default:
			frame.release()
			return
		}
	}
}
