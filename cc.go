package main

import (
	"math"
	"time"
)

// Congestion control for one UDP flow of linkbond/5.
//
// Cellular and satellite links lose packets at random, so loss says little
// about congestion. The flow paces to the delivery rate that acknowledgments
// show, as BBR does, and cuts its rate only for a standing queue or heavy
// loss. A standing queue means that every datagram of a round trip waited:
// the lowest one-way delay of the round stays well above its recent floor.
// One-way delay leaves out the queue on the return path, which a transfer in
// the other direction fills. A cellular link delays even a light flow by
// several milliseconds that change from round to round, so the limit follows
// the jitter the flow measures.
//
// Now and then the flow sends 25% faster to look for more capacity. A cell
// tower needs a moment to grant it, so a probe lasts up to 200 ms while the
// queue stays short, and longer while the rate grows. The next rounds drain
// what it queued. In the steady rounds between probes the flow slows a little
// when more than half the allowed queue stands.
//
// A standing queue first makes the flow send 25% slower for a few rounds.
// Other traffic on the WAN keeps its share: if the queue is still there, this
// flow gives up 15% of its rate per round until it drains. A queue that never
// drains ages into the floor after 2.5 to 5 seconds, so a link whose base
// delay rises (a satellite handover, a new cell) does not starve the tunnel
// either.
const (
	ccStartupGain = 2.885 // 2/ln 2, as in BBR: faster than a TCP slow start inside the tunnel.
	ccDrainGain   = 1 / ccStartupGain
	ccProbeGain   = 1.25
	ccProbeMax    = 2   // After probes in a row that found more capacity.
	ccMore        = 1.1 // A probe that raised the rate this much found capacity.
	ccMuchMore    = 1.2 // It got about all it asked for, so the next one asks for more.
	ccSteady      = 6   // Rounds between probes. Up to four times as many after probes that found nothing.
	ccProbeTime   = 200 * time.Millisecond
	ccProbeQueue  = 40 * time.Millisecond // Most extra queue allowed while probing.
	ccProbeDrain  = 0.75
	ccBackoff     = 0.85
	ccPatience    = 4  // Rounds in a row with a queue before the flow yields.
	ccRounds      = 10 // Rounds a delivery rate peak counts for.
	ccFloorWindow = 2500 * time.Millisecond
	ccMinQueue    = 10 * time.Millisecond
	ccJitterEvery = 5 * time.Millisecond
	ccInitial     = 10 // Datagrams in the first round trip.
)

type rttEstimate struct {
	srtt, rttvar, latest, min time.Duration
	ackDelay                  time.Duration    // Smoothed delay the receiver adds before acknowledging.
	floor                     [2]time.Duration // Lowest sample in this and the previous window.
	floorAt                   time.Time
}

// Take one sample, less the receiver's acknowledgment delay unless that
// would go below the lowest sample seen (RFC 9002, section 5.3).
func (r *rttEstimate) observe(now time.Time, sample, ackDelay time.Duration) {
	if sample <= 0 {
		return
	}
	if r.min == 0 || sample < r.min {
		r.min = sample
	}
	if sample-ackDelay >= r.min {
		sample -= ackDelay
	}
	r.ackDelay = (7*r.ackDelay + ackDelay) / 8
	r.latest = sample
	if r.srtt == 0 {
		r.srtt, r.rttvar = sample, sample/2
	} else {
		r.rttvar = (3*r.rttvar + (r.srtt - sample).Abs()) / 4
		r.srtt = (7*r.srtt + sample) / 8
	}
	if r.floorAt.IsZero() || now.Sub(r.floorAt) > ccFloorWindow {
		r.floor = [2]time.Duration{sample, r.floor[0]}
		r.floorAt = now
	} else if sample < r.floor[0] {
		r.floor[0] = sample
	}
}

// The path's round trip without a queue.
func (r *rttEstimate) base() time.Duration {
	b := r.floor[0]
	if r.floor[1] > 0 {
		b = min(b, r.floor[1])
	}
	return b
}

type ccPhase byte

const (
	ccStartup ccPhase = iota
	ccDrain
	ccCruise
)

// Delivery state at the time a packet was sent, for a rate sample when it
// is acknowledged (draft-cheng-iccrg-delivery-rate-estimation).
type deliveryMark struct {
	delivered   uint64
	deliveredAt time.Time
	firstAt     time.Time
	at          time.Time
	limited     bool
}

// The lowest one-way delay in this and the previous window. The two hosts'
// clocks differ by a constant, which cancels in the difference to the floor.
type delayFloor struct {
	floor   [2]int32
	floorAt time.Time
}

func (f *delayFloor) observe(now time.Time, delay int32) {
	if f.floorAt.IsZero() || now.Sub(f.floorAt) > ccFloorWindow {
		f.floor = [2]int32{delay, f.floor[0]}
		if f.floorAt.IsZero() {
			f.floor[1] = delay
		}
		f.floorAt = now
	} else if delay-f.floor[0] < 0 {
		f.floor[0] = delay
	}
}

// How long a datagram waited beyond the floor, in microseconds.
func (f *delayFloor) queued(delay int32) int32 {
	base := f.floor[0]
	if f.floor[1]-base < 0 {
		base = f.floor[1]
	}
	return delay - base
}

type congestion struct {
	rtt         rttEstimate
	oneWayFloor delayFloor
	roundQueue  int32   // Lowest queueing delay this round, in microseconds, or -1 without a sample.
	samples     int     // One-way delay samples this round.
	lastQueue   int32   // roundQueue of the previous round.
	jitter      float64 // Mean deviation of the one-way delay in steady rounds, in microseconds.
	delayMean   float64
	jitterAt    time.Time
	deep        bool // Allow longer queues on a jittery link.
	lowLatency  bool
	standing    int     // Rounds in a row with a queue.
	bw          float64 // Bytes per second.
	peaks       [ccRounds]float64
	round       uint64
	roundEnd    uint64 // The round ends when a packet sent after this many delivered bytes is acknowledged.
	acked, lost int    // Packets this round.
	ended       bool
	since       time.Time // Rate samples from packets sent before a backoff describe the old queue.
	phase       ccPhase
	cycle       int
	trim        float64 // Gain of the steady rounds, at most 1.
	probeFrom   float64 // Rate when the current probe started, or last grew.
	probeAt     time.Time
	found       int  // Probes in a row that found more capacity.
	missed      int  // Probes in a row that did not.
	yielded     bool // Probe as soon as the queue behind a backoff is gone.
	plateau     int
	plateauBW   float64
	drained     int // Rounds in the drain phase.
	delivered   uint64
	deliveredAt time.Time
	firstAt     time.Time
	limitedTo   uint64 // Nonzero while the sender has less data than the path can take.
	inflight    uint64
	newest      deliveryMark // Of the most recently sent packet acknowledged by this ACK.
	sampled     bool
	filled      bool      // The round's last rate sample was taken with a full pipe.
	before      float64   // Rate before a run of backoffs for loss, or before a stall.
	outageSince time.Time // Nonzero while the path is stalled.
	excused     time.Time // Losses of packets sent before this are not congestion.
}

// A rate this flow measured before skips the startup phase. Otherwise start
// from ten datagrams per round trip or a hint from the TCP connection.
func (c *congestion) reset(rtt time.Duration, known, hint float64) {
	jitter := c.jitter
	if jitter == 0 {
		jitter = 1000
	}
	*c = congestion{rtt: c.rtt, oneWayFloor: c.oneWayFloor, jitter: jitter, deep: c.deep, lowLatency: c.lowLatency, roundQueue: -1, trim: 1}
	if c.rtt.srtt == 0 && rtt > 0 {
		c.rtt.observe(time.Now(), rtt, 0)
	}
	// Like Linux, treat rate samples as app-limited until the first delivery,
	// so a lone first datagram cannot lower the starting rate.
	c.limitedTo = 1
	if known > 0 {
		c.bw, c.phase = known, ccCruise
		c.probe(time.Now(), false)
	} else {
		c.bw = max(hint, float64(ccInitial*datagramMax)/c.smoothed().Seconds())
	}
	c.peaks[0] = c.bw
}

// The floor, or before it exists the smoothed RTT, or a guess.
func (c *congestion) smoothed() time.Duration {
	if base := c.rtt.base(); base > 0 {
		return base
	}
	if c.rtt.srtt > 0 {
		return c.rtt.srtt
	}
	return 100 * time.Millisecond
}

func (c *congestion) gain() float64 {
	switch c.phase {
	case ccStartup:
		return ccStartupGain
	case ccDrain:
		return ccDrainGain
	}
	if c.cycle >= 2 {
		if c.limitedTo > 0 {
			return ccProbeGain // Let a sender inside the tunnel show that it can go faster.
		}
		return c.trim
	}
	if c.cycle == 1 && c.standing == 0 && time.Duration(c.lastQueue)*time.Microsecond < c.queueLimit()/2 {
		return 1 // The probe left nothing to drain.
	}
	if c.cycle == 0 {
		return min(ccProbeMax, ccProbeGain+float64(c.found)/4)
	}
	return ccProbeDrain
}

// Pacing rate in bytes per second.
func (c *congestion) pacing() float64 {
	return max(c.gain()*c.bw, float64(4*datagramMax)/c.smoothed().Seconds())
}

// Bytes the scheduler may assign to the path beyond those it has already
// confirmed: enough to keep the current pacing rate busy until the
// acknowledgment returns, plus a few milliseconds and datagrams so the
// pacer does not wait for the scheduler. The rest waits in LinkBond's flow
// queue, where CoDel manages it.
func (c *congestion) credit(lead time.Duration) uint64 {
	flight := max(c.gain(), 1) * c.bw * (c.roundTrip() + c.rtt.ackDelay).Seconds()
	return uint64(flight+c.bw*(lead+8*time.Millisecond).Seconds()) + 16<<10
}

func (c *congestion) sent(p *deliveryMark, size int, now time.Time) {
	if c.inflight == 0 {
		c.firstAt, c.deliveredAt = now, now
	}
	*p = deliveryMark{c.delivered, c.deliveredAt, c.firstAt, now, c.limitedTo > 0}
	c.inflight += uint64(size)
}

// The tunnel ran out of data with room left in the window, so rate samples
// until the data in flight is delivered show what the senders offered, not
// what the path can take. Many servers pace themselves to the delivery rate
// they see. Without this check, they and this flow would slow each other down.
func (c *congestion) idle() {
	if float64(c.inflight) < c.window() {
		c.limitedTo = max(1, c.delivered+c.inflight)
	}
}

func (c *congestion) ack(p *deliveryMark, size int, now time.Time) {
	c.inflight -= min(c.inflight, uint64(size))
	c.delivered += uint64(size)
	c.deliveredAt = now
	c.acked++
	if !c.sampled || p.at.After(c.newest.at) {
		c.newest, c.sampled = *p, true
		c.firstAt = p.at
	}
	if p.delivered >= c.roundEnd {
		c.ended = true
	}
}

func (c *congestion) lose(size int, sentAt time.Time) {
	c.inflight -= min(c.inflight, uint64(size))
	if !sentAt.Before(c.excused) {
		c.lost++
	}
}

// The path stopped answering. Called again while the stall lasts.
func (c *congestion) stalled(now time.Time) {
	if c.outageSince.IsZero() {
		c.outageSince = now
		c.before = max(c.before, c.bw)
	}
}

// The path answers again. What it lost meanwhile says nothing about
// congestion, and its capacity is probably what it was, so search for it at
// the startup rate. Startup stops at the first queue it builds.
func (c *congestion) recovered(now time.Time) {
	if c.outageSince.IsZero() {
		return
	}
	c.outageSince, c.excused = time.Time{}, now
	c.restart(now)
}

func (c *congestion) restart(now time.Time) {
	c.phase, c.plateau, c.plateauBW, c.before = ccStartup, 0, 0, 0
	c.since = now
}

func (c *congestion) observe(now time.Time, sample, ackDelay time.Duration) {
	c.rtt.observe(now, sample, ackDelay)
}

// A data datagram's one-way delay in microseconds, plus the clock offset.
// Startup and probes end as soon as eight samples of a round all saw a queue:
// a round at the startup rate can otherwise fill a deep buffer for seconds.
func (c *congestion) oneWay(now time.Time, delay int32) {
	c.oneWayFloor.observe(now, delay)
	if q := max(0, c.oneWayFloor.queued(delay)); c.roundQueue < 0 || q < c.roundQueue {
		c.roundQueue = q
	}
	if c.phase == ccCruise && c.cycle >= 1 && c.standing == 0 && now.Sub(c.jitterAt) >= ccJitterEvery {
		queue := float64(c.oneWayFloor.queued(delay))
		if queue > float64(c.queueLimit()/time.Microsecond) {
			// A queue, not jitter.
		} else if now.Sub(c.jitterAt) < 10*ccJitterEvery {
			c.jitter += (math.Abs(queue-c.delayMean) - c.jitter) / 32
			c.delayMean += (queue - c.delayMean) / 8
		} else {
			c.delayMean = queue
		}
		c.jitterAt = now
	}
	if c.samples++; c.samples < 8 || time.Duration(c.roundQueue)*time.Microsecond <= c.limit() {
		return
	}
	if c.phase == ccStartup {
		c.backoff(now)
	} else if c.phase == ccCruise && c.cycle == 0 {
		c.probed(now, true)
	}
}

// The delay that counts as a queue: half of the base round trip, or more on a
// link whose delay varies by itself. A cell tower grants more airtime to a
// device with more data waiting. Auto uses the deeper queue for Bonded
// and a shorter one for Redundant. Low latency also limits probe queues.
func (c *congestion) queueLimit() time.Duration {
	jitter := time.Duration(c.jitter) * time.Microsecond
	if c.lowLatency {
		return max(ccMinQueue, min(c.rtt.base()/2, 3*jitter))
	}
	noise := min(c.rtt.base(), 4*jitter)
	if c.deep {
		noise = 2 * noise
	}
	return max(ccMinQueue, c.rtt.base()/2, noise)
}

// A probe may queue more, but only on a jittery link: a steady one shows its
// capacity at once.
func (c *congestion) limit() time.Duration {
	limit := c.queueLimit()
	if !c.lowLatency && c.phase == ccCruise && c.cycle == 0 {
		limit += min(ccProbeQueue, time.Duration(16*c.jitter)*time.Microsecond)
	}
	return limit
}

// The most the flow keeps in flight: twice what the pacing rate delivers in
// a round trip, as BBR's congestion window. Copies have no credit limit, so
// without it a high rate estimate could fill the link's buffer.
func (c *congestion) window() float64 {
	gain := 2.0
	if c.phase == ccStartup {
		gain = ccStartupGain
	}
	return gain*c.bw*(c.roundTrip()+c.rtt.ackDelay).Seconds() + 4*datagramMax
}

// The smoothed RTT, which includes a queue on the return path that a
// transfer in the other direction builds. The forward queue stays short.
func (c *congestion) roundTrip() time.Duration {
	return max(c.rtt.srtt, c.smoothed())
}

// Called once per ACK after ack, lose and observe.
func (c *congestion) update(now time.Time) {
	if c.limitedTo > 0 && c.delivered > c.limitedTo {
		c.limitedTo = 0
	}
	if c.sampled {
		s := c.newest
		c.sampled = false
		interval := max(s.at.Sub(s.firstAt), now.Sub(s.deliveredAt))
		c.filled = !s.limited
		if interval > 0 && interval >= c.rtt.min && !s.at.Before(c.since) {
			rate := float64(c.delivered-s.delivered) / interval.Seconds()
			if slot := &c.peaks[c.round%ccRounds]; (!s.limited || rate > c.bw) && rate > *slot {
				*slot = rate
			}
		}
		peak := 0.0
		for _, r := range c.peaks {
			peak = max(peak, r)
		}
		// Without a fresh sample, as while the sender has little to send, keep the estimate.
		if peak > 0 {
			c.bw = peak
		}
	}
	if c.ended {
		c.endRound(now)
	}
}

func (c *congestion) endRound(now time.Time) {
	standing := time.Duration(max(0, c.roundQueue)) * time.Microsecond
	queued := c.roundQueue >= 0 && standing > c.limit()
	c.trim = min(1, max(0.9, 1-(standing-c.queueLimit()/2).Seconds()/c.smoothed().Seconds()))
	if !queued {
		c.standing = 0
	} else {
		c.standing++
	}
	if c.phase == ccDrain {
		// The drain removes the queue startup built without lowering the rate,
		// for up to three rounds.
		if c.drained++; !queued || c.drained >= 3 {
			c.phase, c.cycle, c.yielded = ccCruise, 1, true
		}
	} else if c.lost*5 > c.acked+c.lost {
		// Heavy loss, as from a policer or a failing link.
		c.before = max(c.before, c.bw)
		c.backoff(now)
	} else if c.phase == ccCruise && c.cycle == 0 {
		c.probed(now, queued)
	} else if queued && c.phase == ccCruise && c.standing <= ccPatience {
		// Drain before lowering the rate. A cellular delay spike or the queue
		// of a probe ends within a few rounds, and a cut would then drop
		// packets of the connections inside the tunnel for nothing.
		if c.cycle != 1 {
			c.cycle, c.yielded = 1, true
		}
	} else if queued {
		c.backoff(now)
	} else if c.phase == ccCruise && c.before > 0 && c.bw < 0.7*c.before {
		// The loss stopped and left the rate far below where it was.
		c.restart(now)
	} else {
		if c.bw >= c.before {
			c.before = 0
		}
		switch c.phase {
		case ccStartup:
			// Only a round that had more to send than the path took shows a plateau.
			if c.bw >= 1.25*c.plateauBW {
				c.plateau, c.plateauBW = 0, c.bw
			} else if c.filled {
				if c.plateau++; c.plateau >= 3 {
					c.phase = ccDrain
				}
			}
		case ccCruise:
			c.cycle++
			// A probe's last datagrams are acknowledged in the round after it.
			more := c.cycle == 2 && c.bw >= ccMore*c.probeFrom
			if more || (c.cycle == 2 && c.yielded) || c.cycle > 1+ccSteady<<min(c.missed, 2) {
				c.probe(now, more)
			}
		}
	}
	c.lastQueue = c.roundQueue
	c.round++
	c.roundEnd = c.delivered
	c.roundQueue, c.samples, c.acked, c.lost, c.ended = -1, 0, 0, 0, false
	c.peaks[c.round%ccRounds] = 0
}

// Start a probe. With more, the last one found capacity.
func (c *congestion) probe(now time.Time, more bool) {
	if more {
		c.missed = 0
		if c.bw >= ccMuchMore*c.probeFrom {
			c.found++
		}
	}
	c.cycle, c.yielded, c.probeFrom, c.probeAt = 0, false, c.bw, now
}

// A round of a probe ended. A cell tower needs a few hundred milliseconds to
// grant the airtime for a higher rate, so one round without a gain proves
// little. Keep probing while the rate grows.
func (c *congestion) probed(now time.Time, queued bool) {
	more := c.bw >= ccMore*c.probeFrom
	if more {
		c.probe(now, true)
	}
	if queued || (!more && now.Sub(c.probeAt) >= ccProbeTime) {
		if !more {
			c.found = 0
			c.missed++
		}
		c.cycle = 1
	}
}

func (c *congestion) backoff(now time.Time) {
	c.bw *= ccBackoff
	for i := range c.peaks {
		c.peaks[i] = min(c.peaks[i], c.bw)
	}
	c.since = now
	if c.phase == ccStartup {
		c.phase = ccDrain
	} else if c.phase == ccCruise {
		c.cycle, c.found, c.missed, c.yielded = 1, 0, 0, true
	}
}
