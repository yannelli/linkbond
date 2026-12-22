package main

import (
	"testing"
	"time"
)

func TestRepairWindow(t *testing.T) {
	var w repairWindow
	w.remember(1, getFrame(1))
	for i := range repairLimit {
		w.remember(uint64(i+2), getFrame(2))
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

func TestRepairWhileWriterStillOwnsPacket(t *testing.T) {
	b, tun := makeEnd(t, false)
	b.active = 1
	now := time.Now()
	src := &lane{stats: &health{}, queue: make(chan *packetFrame, 1), feedbackAt: now}
	dst := &lane{stats: &health{tier: backup}, queue: make(chan *packetFrame, 1), feedbackAt: now}
	src.partialReceipts.Store(true)
	b.lanes[1], b.lanes[2] = src, dst
	tun.in <- []byte{0x45, 0, 0, 20, 0, 1, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1}
	waitFor(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(src.queue) == 1 && len(dst.queue) == 1 && b.progress == nil
	})
	original, retry := <-src.queue, <-dst.queue
	original.release()
	if retry.refs.Load() != 1 || retry.n != 20 || order.Uint16(retry.buf[:]) != dataStriped|20 {
		t.Fatal("original writer retired the retry buffer")
	}
	retry.release()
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

func TestPacedRepairLeavesRoomForNewTraffic(t *testing.T) {
	b, p, survivor := testSender(t)
	defer p.close()
	now := time.Now()
	failed := &lane{stats: &health{}, udp: &datagramPath{id: 2}, progressAt: now}
	b.lanes[2] = failed
	for i := range cap(survivor.queue) {
		failed.pending.remember(uint64(i+1)*1200, getFrame(1200))
	}
	b.repair(failed, now)
	if len(survivor.queue) == 0 || len(survivor.queue) == cap(survivor.queue) || failed.pending.used == 0 {
		t.Fatal("expected a partial batch of repairs")
	}
	survivor.assigned = 1 << 20
	urgent := getFrame(64)
	urgent.thin = true
	if !b.stripe(urgent, false) {
		t.Fatal("a low-rate flow waited behind the repair backlog")
	}
	got := 0
	for len(survivor.queue) > 0 {
		for len(survivor.queue) > 0 {
			(<-survivor.queue).release()
			got++
		}
		b.repair(failed, now)
	}
	survivor.pending.clear()
	if got != cap(survivor.queue)+1 || failed.pending.used != 0 {
		t.Fatalf("lost or repeated a repair: %d frames", got)
	}
}

func TestRepairStrandedStripes(t *testing.T) {
	for _, reason := range []string{"stall", "detach"} {
		t.Run(reason, func(t *testing.T) {
			b := newBond(nil, false)
			now := time.Now()
			for id := uint32(1); id <= 2; id++ {
				b.lanes[id] = &lane{queue: make(chan *packetFrame, 32), stats: &health{}, feedbackAt: now}
			}
			src, dst := b.lanes[1], b.lanes[2]
			for seq := uint64(1); seq <= 16; seq++ {
				frame := getFrame(1200)
				frame.thin = seq == 9
				order.PutUint16(frame.buf[:], dataStriped|1200)
				order.PutUint64(frame.buf[2:], seq)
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
			// The low-rate flow's packet goes first, the rest in order.
			for _, seq := range []uint64{9, 3, 4, 5, 6, 7, 8, 10, 11, 12, 13, 14, 15, 16} {
				frame := <-dst.queue
				if order.Uint64(frame.buf[2:]) != seq || order.Uint16(frame.buf[:]) != dataStriped|1200 {
					t.Fatal("changed sequence, order or frame type")
				}
				frame.release()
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
