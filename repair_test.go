package main

import (
	"testing"
	"time"
)

func TestRepairWindow(t *testing.T) {
	var w repairWindow
	w.remember(1, []byte{1})
	for i := range len(w.items) {
		w.remember(uint64(i+2), []byte{2})
	}
	if w.used != len(w.items) || w.items[w.first].end != 2 {
		t.Fatal("repair window did not evict only the oldest stripe")
	}
	w.confirm(uint64(len(w.items)))
	if w.used != 1 || w.items[w.first].end != uint64(len(w.items)+1) {
		t.Fatal("cumulative receipt failed across ring wrap")
	}
	w.confirm(uint64(len(w.items) + 1))
	for _, entry := range w.items {
		if entry.frame != nil {
			t.Fatal("retained an acknowledged packet")
		}
	}
}

func TestSmallStripeReceipts(t *testing.T) {
	now := time.Now()
	l := &lane{stats: &health{}, assigned: 100, progressAt: now}
	if l.stuck(now.Add(100 * time.Millisecond)) {
		t.Fatal("mistook a legacy peer waiting for its heartbeat for a stalled link")
	}
	l.partialReceipts.Store(true)
	if !l.stuck(now.Add(100 * time.Millisecond)) {
		t.Fatal("failed to detect a missing short receipt")
	}
}

func TestRepairStrandedStripes(t *testing.T) {
	for _, reason := range []string{"stall", "detach"} {
		t.Run(reason, func(t *testing.T) {
			b := newBond(nil, false)
			now := time.Now()
			for id := uint32(1); id <= 2; id++ {
				b.lanes[id] = &lane{queue: make(chan []byte, 32), stats: &health{}, feedbackAt: now}
			}
			src, dst := b.lanes[1], b.lanes[2]
			for seq := uint64(1); seq <= 16; seq++ {
				frame := make([]byte, header+1200)
				order.PutUint16(frame, dataStriped|1200)
				order.PutUint64(frame[2:], seq)
				src.account(frame, now)
				src.pending.remember(src.assigned, frame)
			}
			if _, err := b.feedback(1, src, 0, 2400); err != nil {
				t.Fatal(err)
			}
			now = src.progressAt
			b.checkProgress(now.Add(20 * time.Millisecond))
			if len(dst.queue) > 0 {
				t.Fatal("retried a healthy stripe")
			}
			if reason == "stall" {
				b.checkProgress(now.Add(80 * time.Millisecond))
			} else {
				b.detach(1, src)
			}
			b.checkProgress(now.Add(100 * time.Millisecond))
			if len(dst.queue) != 14 || dst.assigned != 14*1200 || src.pending.used+dst.pending.used != 0 {
				t.Fatal("repair lost, repeated or miscounted packets")
			}
			for seq := uint64(3); seq <= 16; seq++ {
				frame := <-dst.queue
				if order.Uint64(frame[2:]) != seq || order.Uint16(frame) != dataStriped|1200 {
					t.Fatal("changed sequence, order or frame type")
				}
			}
			if _, err := b.feedback(2, dst, 0, dst.assigned); err != nil {
				t.Fatal(err)
			}
			if reason == "stall" {
				if _, err := b.feedback(1, src, 0, src.assigned); err != nil {
					t.Fatal(err)
				}
				dst.stats.rtt.Store(int64(10 * time.Millisecond))
				if b.choosePath(now.Add(150*time.Millisecond)) != dst {
					t.Fatal("a late receipt immediately reclaimed traffic")
				}
				b.detach(2, dst)
				if b.choosePath(now.Add(160*time.Millisecond)) != src {
					t.Fatal("cooldown prevented use of the only working path")
				}
			}
		})
	}
}
