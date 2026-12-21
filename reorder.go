package main

import (
	"log"
	"sync"
	"time"
)

const (
	reorderLimit = 16384                  // Ring size. Must be a power of two.
	reorderWait  = 150 * time.Millisecond // Shortest wait for a missing packet.
	reorderMax   = 350 * time.Millisecond // An inner connection retransmits on its own after about this long.
	orderedFlows = 1024
)

// Striped packets carry one sequence for the whole tunnel, but only packets
// of the same connection need each other's order. The queue holds a packet
// while an earlier one of its own connection may still be on the way, and
// lets everything else through. Slots stay occupied, marked done, until the
// tunnel sequence passes them.
type reorderQueue struct {
	sync.Mutex
	next  uint64
	ring  []*packetFrame
	held  int // Slots still waiting to be written.
	done  int // Slots written ahead of the tunnel sequence.
	timer *time.Timer
	flows [orderedFlows]orderedFlow
	out   tunWriter
}

// One inner TCP connection in one direction, or a low-rate flow of another
// protocol. Held packets form a chain in arrival order.
type orderedFlow struct {
	hash       uint32
	known      bool   // expect is valid.
	expect     uint32 // Next TCP sequence number in order.
	head, tail *packetFrame
	since      time.Time
	now, prior int
}

func (q *reorderQueue) reset() {
	q.Lock()
	defer q.Unlock()
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.next = 1
	for i := range q.flows {
		q.flows[i].unchain()
		q.flows[i] = orderedFlow{}
	}
	for i, frame := range q.ring {
		if frame != nil {
			frame.release()
			q.ring[i] = nil
		}
	}
	q.held, q.done = 0, 0
}

func (f *orderedFlow) unchain() {
	for f.head != nil {
		frame := f.head
		f.head, frame.next = frame.next, nil
		frame.release()
	}
	f.tail = nil
}

// A stalled path either resumes after its own retransmission or the peer
// resends its packets on another path. Both take about two round trips of
// the slower path, so a fixed wait drops recoverable packets on long paths.
func gapWait(fastest, slowest time.Duration) time.Duration {
	return min(reorderMax, max(reorderWait, 2*slowest+fastest/2+60*time.Millisecond))
}

type segment struct {
	hash     uint32
	seq, end uint32
	tcp      bool // A TCP segment that occupies sequence space.
	syn      bool
	free     bool // Order does not matter to the receiver.
}

// Sequence numbers further apart than this belong to different connections.
func near(a, b uint32) bool {
	d := int32(a - b)
	return d > -1<<24 && d < 1<<24
}

// Classify an inner packet for ordering.
func inspect(packet []byte) (s segment) {
	s.hash = flowHash(packet)
	ihl := int(packet[0]&15) * 4
	fragment := order.Uint16(packet[6:])&0x3fff != 0
	if packet[9] != 6 || fragment || len(packet) < ihl+20 {
		s.free = packet[9] == 1 && !fragment
		return s
	}
	segmentHeader := packet[ihl:]
	payload := len(packet) - ihl - int(segmentHeader[12]>>4)*4
	flags := segmentHeader[13]
	if payload < 0 {
		return s
	}
	if flags&7 != 0 { // FIN, SYN and RST each take one sequence number or end the connection.
		payload++
	}
	if payload == 0 || flags&4 != 0 {
		s.free = true
		return s
	}
	s.tcp = true
	s.seq = order.Uint32(segmentHeader[4:])
	s.end = s.seq + uint32(payload)
	s.syn = flags&2 != 0
	s.free = s.syn
	return s
}

func (q *reorderQueue) flow(hash uint32) *orderedFlow {
	f := &q.flows[hash%orderedFlows]
	if f.hash != hash {
		f.unchain()
		*f = orderedFlow{hash: hash}
	}
	return f
}

func (b *bond) writePacket(packet []byte, owner *packetFrame) error {
	if err := b.reorder.out.add(packet, owner); err != nil {
		return err
	}
	b.rx.Add(uint64(len(packet)))
	return nil
}

// Write a packet and whatever it unblocks in its own connection.
func (b *bond) pass(packet []byte, owner *packetFrame, s segment) error {
	if err := b.writePacket(packet, owner); err != nil {
		return err
	}
	if !s.tcp {
		return nil
	}
	q := &b.reorder
	f := q.flow(s.hash)
	if s.syn || (f.known && !near(s.end, f.expect)) {
		f.unchain()
		f.known = false
	}
	if !f.known || int32(s.end-f.expect) > 0 {
		f.known, f.expect = true, s.end
	}
	for f.head != nil {
		frame := f.head
		if !frame.done {
			if int32(frame.seq-f.expect) > 0 {
				break
			}
			if err := b.writePacket(frame.buf[:frame.n], frame); err != nil {
				return err
			}
			frame.done = true
			q.held--
			q.done++
			if int32(frame.end-f.expect) > 0 {
				f.expect = frame.end
			}
		}
		if f.head = frame.next; f.head == nil {
			f.tail = nil
		}
		frame.next = nil
		frame.release()
	}
	return nil
}

// Only striped traffic waits for missing sequences. Bound both memory and
// delay so a failed path cannot block the remaining paths or an idle stream.
func (b *bond) output(seq uint64, packet []byte, striped bool) error {
	q := &b.reorder
	if !striped {
		if err := b.flushPending(); err != nil {
			return err
		}
	} else if seq > q.next && seq-q.next >= reorderLimit {
		if err := b.skipTo(seq - reorderLimit + 1); err != nil {
			return err
		}
	}
	s := inspect(packet)
	if !striped || seq <= q.next {
		if err := b.pass(packet, nil, s); err != nil {
			return err
		}
		if seq >= q.next {
			return b.skipTo(seq + 1)
		}
		return nil
	}
	if q.ring == nil {
		q.ring = make([]*packetFrame, reorderLimit)
	}
	now := time.Now()
	f := q.flow(s.hash)
	if !s.tcp && !s.free {
		// Other protocols keep the tunnel's order unless the flow is too small to care.
		if now.Sub(f.since) > 500*time.Millisecond {
			f.prior = f.now
			if now.Sub(f.since) > time.Second {
				f.prior = 0
			}
			f.since, f.now = now, 0
		}
		f.now += len(packet)
		s.free = f.now+f.prior < thinBytes
	}
	if s.tcp && f.known && !near(s.seq, f.expect) {
		f.unchain()
		f.known = false
	}
	if s.free || (s.tcp && f.known && int32(s.seq-f.expect) <= 0) {
		mark := getFrame(0)
		mark.done = true
		q.ring[seq%reorderLimit] = mark
		q.done++
		return b.pass(packet, nil, s)
	}
	frame := getFrame(len(packet))
	copy(frame.buf[:], packet)
	frame.at, frame.done, frame.seq, frame.end = now, false, s.seq, s.end
	q.ring[seq%reorderLimit] = frame
	q.held++
	if s.tcp {
		if f.tail == nil {
			f.head = frame.retain()
		} else {
			f.tail.next = frame.retain()
		}
		f.tail = frame
	}
	if q.timer == nil {
		q.timer = time.AfterFunc(time.Duration(b.gapWait.Load()), b.expire)
	}
	return nil
}

// Each gap waits from the arrival of the first packet behind it. A stale
// timer from before a reset only runs this check early.
func (b *bond) expire() {
	q := &b.reorder
	q.Lock()
	defer q.Unlock()
	if q.timer == nil {
		return
	}
	defer func() {
		if err := q.out.flush(); err != nil {
			log.Print(err)
		}
	}()
	for q.held > 0 {
		first := q.first()
		if wait := time.Until(q.ring[first%reorderLimit].at.Add(time.Duration(b.gapWait.Load()))); wait > 0 {
			q.timer.Reset(wait)
			return
		}
		if err := b.skipTo(first); err != nil {
			log.Print(err)
			break
		}
	}
	q.timer = nil
}

// The first sequence still waiting to be written. Requires held > 0.
func (q *reorderQueue) first() uint64 {
	seq := q.next
	for {
		if frame := q.ring[seq%reorderLimit]; frame != nil && !frame.done {
			return seq
		}
		seq++
	}
}

// Give up on every sequence before seq, then write the packets that follow
// it without a gap.
func (b *bond) skipTo(seq uint64) error {
	q := &b.reorder
	for q.held+q.done > 0 {
		frame := q.ring[q.next%reorderLimit]
		if frame == nil && q.next >= seq {
			break
		}
		if frame != nil {
			q.ring[q.next%reorderLimit] = nil
			if frame.done {
				q.done--
			} else {
				q.held--
				frame.done = true
				if err := b.pass(frame.buf[:frame.n], frame, inspect(frame.buf[:frame.n])); err != nil {
					frame.release()
					return err
				}
			}
			frame.release()
		}
		q.next++
	}
	q.next = max(q.next, seq)
	return nil
}

func (b *bond) flushPending() error {
	q := &b.reorder
	for q.held > 0 {
		if err := b.skipTo(q.first()); err != nil {
			return err
		}
	}
	return nil
}
