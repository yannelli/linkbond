package main

import (
	"testing"
	"time"
)

func TestKernelStall(t *testing.T) {
	var w kernelWatch
	now := time.Now()
	k := kernelInfo{unacked: 3, acked: 1000, minRTT: 40 * time.Millisecond}
	w.update(now, k)
	if w.update(now.Add(90*time.Millisecond), k); w.stalled {
		t.Fatal("two round trips without an acknowledgment are normal")
	}
	if w.update(now.Add(130*time.Millisecond), k); !w.stalled {
		t.Fatal("missed a connection that stopped acknowledging data")
	}
	k.acked = 2000
	if w.update(now.Add(140*time.Millisecond), k); w.stalled {
		t.Fatal("an acknowledgment did not clear the stall")
	}
	k.unacked = 0
	if w.update(now.Add(5*time.Second), k); w.stalled {
		t.Fatal("an idle connection is not stalled")
	}
	k.unacked = 1
	if w.update(now.Add(5*time.Second+10*time.Millisecond), k); w.stalled {
		t.Fatal("counted idle time against new data")
	}
	k.sent, k.retrans = 1000, 5
	w.update(now.Add(6*time.Second), k)
	l := &lane{kernel: w}
	if l.losing(now.Add(6 * time.Second)) {
		t.Fatal("five retransmissions in a thousand segments is congestion")
	}
	k.sent, k.retrans = 1100, 12
	l.kernel.update(now.Add(7*time.Second), k)
	if !l.losing(now.Add(7*time.Second)) || l.losing(now.Add(8*time.Second)) {
		t.Fatal("expected a lossy path for half a second after seven retransmissions in a hundred segments")
	}
}

func TestLivenessWindow(t *testing.T) {
	now := time.Now()
	l := &lane{stats: &health{}, feedbackAt: now}
	if !l.available(now.Add(1900*time.Millisecond)) || l.available(now.Add(2100*time.Millisecond)) {
		t.Fatal("a path without probe history allows two seconds")
	}
	for i := range 4 {
		l.probed(now.Add(time.Duration(i) * 200 * time.Millisecond))
	}
	if !l.available(now.Add(600*time.Millisecond)) || l.available(now.Add(700*time.Millisecond)) {
		t.Fatal("fast probes should shorten the window to 650 ms")
	}
	// The window follows a sender that slows down by doubling.
	at := now.Add(600 * time.Millisecond)
	for _, gap := range []time.Duration{400, 800, 1000, 1000} {
		if l.feedbackAt = at; !l.available(at.Add(gap * time.Millisecond)) {
			t.Fatalf("declared a path dead while its probes slowed to %d ms", gap)
		}
		at = at.Add(gap * time.Millisecond)
		l.probed(at)
	}
	other := &lane{stats: &health{}, feedbackAt: now}
	b := newBond(nil, true)
	b.lanes[1], b.lanes[2] = l, other
	l.feedbackAt = now
	b.doubtOthers(l)
	if other.available(time.Now()) || !l.available(now.Add(time.Second)) {
		t.Fatal("a retry seen on one path should cast doubt on the others only")
	}
	other.feedbackAt = time.Now()
	if !other.available(time.Now()) {
		t.Fatal("fresh feedback did not clear the doubt")
	}
}

func TestCopyReplay(t *testing.T) {
	b := newBond(nil, false)
	now := time.Now()
	first := &lane{stats: &health{}, queue: make(chan *packetFrame, 8), feedbackAt: now}
	spare := &lane{stats: &health{tier: backup}, queue: make(chan *packetFrame, 8), feedbackAt: now}
	b.lanes[1], b.lanes[2] = first, spare
	old, recent := getFrame(100), getFrame(200)
	first.recent.add(old, now.Add(-2*time.Second))
	first.recent.add(recent, now)
	first.kernel.stalled = true
	b.replay(first, now)
	if len(spare.queue) != 1 || (<-spare.queue) != recent || recent.refs.Load() != 1 {
		t.Fatal("expected only the recent copy on the standby path")
	}
	recent.release()
	b.replay(first, now)
	if len(spare.queue) != 0 {
		t.Fatal("replayed a copy twice")
	}
}
