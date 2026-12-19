package main

import (
	"testing"
	"time"
)

func TestPrioritySelection(t *testing.T) {
	now := time.Now()
	b := newBond(nil, false)
	for i, tier := range []linkTier{primary, secondary, backup} {
		l := &lane{stats: &health{tier: tier}, queue: make(chan *packetFrame, 4), feedbackAt: now}
		l.stats.rtt.Store(int64(20-i*9) * int64(time.Millisecond))
		b.lanes[uint32(i+1)] = l
	}
	main, help, reserve := b.lanes[1], b.lanes[2], b.lanes[3]
	if b.choosePath(now) != main {
		t.Fatal("a faster reserved path took an idle primary's traffic")
	}
	main.assigned, main.progressAt = 100000, now
	if b.choosePath(now) != help {
		t.Fatal("a congested primary did not admit secondary")
	}
	help.assigned, help.progressAt = 1<<20, now
	if b.choosePath(now) != main {
		t.Fatal("backup used when a secondary was full")
	}
	main.assigned = 1 << 20
	if b.choosePath(now) != nil {
		t.Fatal("exhausting credits activated backup")
	}
	help.acked = help.assigned
	main.feedbackAt = now.Add(-3 * time.Second)
	if b.choosePath(now) != help {
		t.Fatal("did not promote secondary")
	}
	help.feedbackAt = main.feedbackAt
	if b.choosePath(now) != reserve {
		t.Fatal("did not promote backup after losing both higher priorities")
	}
	main.acked, main.feedbackAt = main.assigned, now
	if b.choosePath(now) != main {
		t.Fatal("backup continued to carry data after recovery")
	}
}

func TestPriorityRepair(t *testing.T) {
	b := newBond(nil, true)
	now := time.Now()
	for i, tier := range []linkTier{primary, secondary, backup} {
		l := &lane{stats: &health{tier: tier}, queue: make(chan *packetFrame, 2), feedbackAt: now}
		b.lanes[uint32(i+1)] = l
	}
	failed, help, reserve := b.lanes[1], b.lanes[2], b.lanes[3]
	help.stats.rtt.Store(int64(50 * time.Millisecond))
	failed.progressAt = now
	failed.pending.remember(100, getFrame(100))
	b.detach(1, failed)
	if len(help.queue) != 1 || len(reserve.queue) != 0 {
		t.Fatal("repair bypassed secondary for a faster backup")
	}
	(<-help.queue).release()
}

func TestLivePrioritiesBothDirections(t *testing.T) {
	client, server, connect, exchange := connectedEnds(t)
	drop, main := connect(1)
	_, reserve := connect(2)
	client.mu.Lock()
	reserve.tier = backup
	client.mu.Unlock()
	waitFor(t, func() bool {
		server.mu.Lock()
		defer server.mu.Unlock()
		return server.lanes[2].stats.tier == backup
	})
	exchange(1)
	waitFor(t, func() bool { active, pending := client.requestMode(true); return active && !pending })
	exchange(2)
	waitFor(t, func() bool { return main.rx.Load() == 40 && main.tx.Load() == 40 })
	if reserve.tx.Load()+reserve.rx.Load() != 0 || reserve.connects.Load() != 1 {
		t.Fatal("standby link carried data or reconnected")
	}
	drop()
	waitFor(t, func() bool { return !main.online.Load() })
	exchange(3)
	waitFor(t, func() bool { return reserve.rx.Load() > 0 && reserve.tx.Load() > 0 })
}
