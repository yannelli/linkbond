package main

import (
	"math"
	"math/bits"
	"time"
)

// Simplified G.107 estimate for G.711 with concealment. A late tunnel
// heartbeat is a proxy for missed playout, not a TCP packet-loss count.
func estimatedMOS(delayMS, latePercent float64) float64 {
	delay := 0.024*delayMS + 0.11*max(0, delayMS-177.3)
	r := max(0, 93.2-delay-95*latePercent/(latePercent+25.1))
	mos := 1 + 0.035*r + 0.000007*r*(r-60)*(100-r)
	return max(1, math.Round(mos*100)/100)
}

type probeQuality struct {
	meanRTT   time.Duration
	late      uint32
	mos       float64
	measured  time.Time
	poorSince time.Time
	goodSince time.Time
}

func (q probeQuality) observe(now time.Time, rtt, jitter time.Duration) probeQuality {
	if q.measured.IsZero() {
		q.meanRTT = rtt
	}
	if now.Sub(q.measured) > 2500*time.Millisecond {
		q.goodSince = time.Time{}
	}
	q.measured = now
	q.meanRTT = (3*q.meanRTT + rtt) / 4
	q.late = (q.late << 1) & ((1 << 20) - 1)
	if rtt > 400*time.Millisecond {
		q.late |= 1
	}
	// Allow 10 ms for packetization and a 20 ms base jitter buffer.
	delay := q.meanRTT/2 + jitter + 30*time.Millisecond
	q.mos = estimatedMOS(float64(delay)/1e6, 5*float64(bits.OnesCount32(q.late)))
	if q.mos >= 3.6 {
		q.poorSince = time.Time{}
	} else if q.poorSince.IsZero() {
		q.poorSince = now
	}
	if q.mos < 4 {
		q.goodSince = time.Time{}
	} else if q.goodSince.IsZero() {
		q.goodSince = now
	}
	return q
}

type networkQuality struct {
	online, poor int
	recovered    bool
}

func (n *networkQuality) include(now time.Time, q *probeQuality) float64 {
	n.online++
	if q == nil {
		return 0
	}
	// A stalled reply extends an already poor interval but cannot prove recovery.
	if !q.poorSince.IsZero() && now.Sub(q.poorSince) >= 6*time.Second {
		n.poor++
	}
	if now.Sub(q.measured) > 2500*time.Millisecond {
		return 0
	}
	if !q.goodSince.IsZero() && q.measured.Sub(q.goodSince) >= 20*time.Second {
		n.recovered = true
	}
	return q.mos
}

func (n networkQuality) useCopies(wasRedundant bool) bool {
	return n.online >= 2 && (n.poor == n.online || (wasRedundant && !n.recovered))
}
