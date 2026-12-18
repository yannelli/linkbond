package main

import (
	"testing"
	"time"
)

func TestProbeMOS(t *testing.T) {
	if v := estimatedMOS(0, 0); v != 4.41 {
		t.Fatalf("default MOS: %v", v)
	}
	for delay := 0.0; delay < 1000; delay++ {
		if v := estimatedMOS(delay, 100); v < 1 || v > 4.5 {
			t.Fatalf("out of range MOS: %v", v)
		}
	}
	now := time.Now()
	q := probeQuality{}.observe(now, 40*time.Millisecond, 0)
	jitter := q.observe(now.Add(time.Second), 40*time.Millisecond, 220*time.Millisecond)
	late := q.observe(now.Add(time.Second), 500*time.Millisecond, 0)
	if q.mos < 4 || jitter.mos >= q.mos || late.mos >= q.mos {
		t.Fatalf("expected delay variation and late probes to lower MOS: %v, %v, %v", q.mos, jitter.mos, late.mos)
	}
}

func TestProbeGaps(t *testing.T) {
	start := time.Now()
	var bad, good probeQuality
	for i := range 5 {
		now := start.Add(time.Duration(i) * time.Second)
		bad = bad.observe(now, 650*time.Millisecond, 0)
		good = good.observe(now, 20*time.Millisecond, 0)
	}
	now := start.Add(8 * time.Second)
	var n networkQuality
	if score := n.include(now, &bad); score != 0 || n.poor != 1 {
		t.Fatal("missed heartbeat discarded prior poor readings or displayed a stale score")
	}
	bad = bad.observe(now, 700*time.Millisecond, 0)
	good = good.observe(now, 20*time.Millisecond, 0)
	if bad.poorSince != start || good.goodSince != now {
		t.Fatal("a probe gap should interrupt recovery only")
	}
}

func TestBalancedTransitions(t *testing.T) {
	now := time.Now()
	var a, b probeQuality
	copies := false
	step := func(first, second time.Duration) networkQuality {
		now = now.Add(time.Second)
		a = a.observe(now, first, 0)
		b = b.observe(now, second, 0)
		var n networkQuality
		n.include(now, &a)
		n.include(now, &b)
		copies = n.useCopies(copies)
		return n
	}
	const good, bad = 20 * time.Millisecond, 650 * time.Millisecond
	for range 25 {
		if step(bad, good).poor > 1 || copies {
			t.Fatal("one poor path triggered redundancy")
		}
	}
	for range 6 {
		step(bad, bad)
		if copies {
			t.Fatal("short dip triggered redundancy")
		}
	}
	for range 5 {
		step(bad, bad)
	}
	if !copies {
		t.Fatal("sustained poor quality did not trigger redundancy")
	}
	for range 45 {
		step(bad, good)
		if b.mos < 4 || now.Sub(b.goodSince) < 20*time.Second {
			if !copies {
				t.Fatal("switched back before sustained recovery")
			}
		} else if copies {
			t.Fatal("ignored sustained recovery")
		}
	}
	if copies {
		t.Fatal("did not return to bonding")
	}
	var n networkQuality
	n.include(now, &a)
	if n.useCopies(true) {
		t.Fatal("single path cannot provide redundancy")
	}
	if n.include(now.Add(4*time.Second), &b) != 0 || n.recovered || n.useCopies(false) {
		t.Fatal("used stale probe evidence")
	}
}
