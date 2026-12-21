package main

import (
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// Packets wait here, not in the kernel's TUN queue, until a path can take
// them. Flow queueing with CoDel (RFC 8290) keeps a transfer from delaying
// other traffic and signals the transfer's sender before the wait grows.
const (
	flowBuckets   = 1024
	flowQuantum   = header + mtu
	queueLimit    = 2048
	codelInterval = 100 * time.Millisecond // At least. A slow path stretches it.
	codelTarget   = 10 * time.Millisecond
	codelCeiling  = 60 * time.Millisecond
	copyTarget    = 15 * time.Millisecond
	thinBytes     = 32 << 10 // A flow under about 256 kbit/s is cheap to copy.
)

type codel struct {
	firstAbove, dropNext time.Time
	count, lastCount     uint32
	dropping             bool
}

// Decide for one packet leaving a queue. more reports that the queue still
// holds other packets, so a drop cannot empty it.
func (c *codel) drop(now time.Time, sojourn, target, interval time.Duration, more bool) bool {
	if sojourn < target || !more {
		c.firstAbove = time.Time{}
		c.dropping = false
		return false
	}
	if c.firstAbove.IsZero() {
		c.firstAbove = now.Add(interval)
		return false
	}
	if now.Before(c.firstAbove) {
		return false
	}
	if c.dropping {
		if now.Before(c.dropNext) {
			return false
		}
		c.count++
		c.dropNext = c.dropNext.Add(codelStep(interval, c.count))
		return true
	}
	c.dropping = true
	recent := c.count - c.lastCount
	c.count = 1
	if recent > 1 && now.Sub(c.dropNext) < 16*interval {
		c.count = recent
	}
	c.dropNext = now.Add(codelStep(interval, c.count))
	c.lastCount = c.count
	return true
}

func codelStep(interval time.Duration, count uint32) time.Duration {
	return time.Duration(float64(interval) / math.Sqrt(float64(count)))
}

type flowQueue struct {
	head, tail *packetFrame
	bytes      int
	deficit    int
	listed     bool
	next       *flowQueue
	shed       codel
	since      time.Time // Start of the current half-second rate window.
	now, prior int       // Bytes in this window and the one before.
}

type flowList struct{ head, tail *flowQueue }

func (l *flowList) add(f *flowQueue) {
	f.next = nil
	if l.tail == nil {
		l.head = f
	} else {
		l.tail.next = f
	}
	l.tail = f
}

func (l *flowList) remove() *flowQueue {
	f := l.head
	if l.head = f.next; l.head == nil {
		l.tail = nil
	}
	return f
}

type frontQueue struct {
	mu         sync.Mutex
	ready      chan struct{}
	flows      [flowBuckets]flowQueue
	fresh, old flowList
	frames     int
	count      atomic.Int32 // Mirrors frames for the TUN reader.
	closed     bool
}

func flowHash(packet []byte) uint32 {
	h := order.Uint32(packet[12:])*0x9e3779b1 ^ order.Uint32(packet[16:])
	h = (h ^ uint32(packet[9])) * 0x85ebca6b
	ihl := int(packet[0]&15) * 4
	if (packet[9] == 6 || packet[9] == 17) && order.Uint16(packet[6:])&0x3fff == 0 && len(packet) >= ihl+4 {
		h = (h ^ order.Uint32(packet[ihl:])) * 0xc2b2ae35
	}
	return h ^ h>>15
}

// Count a packet toward its flow's rate. Called by the TUN reader.
func (q *frontQueue) note(frame *packetFrame, now time.Time) {
	q.mu.Lock()
	f := &q.flows[flowHash(frame.buf[header:header+frame.n])%flowBuckets]
	if now.Sub(f.since) > 500*time.Millisecond {
		f.prior = f.now
		if now.Sub(f.since) > time.Second {
			f.prior = 0
		}
		f.since, f.now = now, 0
	}
	f.now += frame.n
	frame.thin = f.now+f.prior < thinBytes
	frame.at = now
	q.mu.Unlock()
}

// Called by the TUN reader after note. Never waits.
func (q *frontQueue) push(frame *packetFrame) {
	q.mu.Lock()
	f := &q.flows[flowHash(frame.buf[header:header+frame.n])%flowBuckets]
	frame.next = nil
	if f.tail == nil {
		f.head = frame
	} else {
		f.tail.next = frame
	}
	f.tail = frame
	f.bytes += frame.n
	if !f.listed {
		f.listed, f.deficit = true, flowQuantum
		q.fresh.add(f)
	}
	if q.frames++; q.frames > queueLimit {
		q.trim()
	}
	q.count.Store(int32(q.frames))
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// Over the limit, the largest backlog pays.
func (q *frontQueue) trim() {
	fat := &q.flows[0]
	for i := range q.flows {
		if q.flows[i].bytes > fat.bytes {
			fat = &q.flows[i]
		}
	}
	for range 32 {
		frame := fat.take()
		if frame == nil {
			return
		}
		frame.release()
		q.frames--
	}
}

func (f *flowQueue) take() *packetFrame {
	frame := f.head
	if frame == nil {
		return nil
	}
	if f.head = frame.next; f.head == nil {
		f.tail = nil
	}
	frame.next = nil
	f.bytes -= frame.n
	return frame
}

// Called with q.mu held. Returns nil when nothing is queued.
func (q *frontQueue) next(now time.Time, target, interval time.Duration) *packetFrame {
	for {
		list := &q.fresh
		if list.head == nil {
			if list = &q.old; list.head == nil {
				return nil
			}
		}
		f := list.head
		if f.deficit <= 0 {
			f.deficit += flowQuantum
			q.old.add(list.remove())
			continue
		}
		var frame *packetFrame
		for {
			if frame = f.take(); frame == nil {
				break
			}
			q.frames--
			if !f.shed.drop(now, now.Sub(frame.at), target, interval, f.bytes > mtu) || markCongestion(frame.buf[header:header+frame.n]) {
				break
			}
			frame.release()
		}
		if frame == nil {
			// A flow that empties while new gets one pass through the old list first.
			list.remove()
			if list == &q.fresh && q.old.head != nil {
				q.old.add(f)
			} else {
				f.listed = false
			}
			continue
		}
		f.deficit -= frame.n
		return frame
	}
}

// Called by the sender. Returns nil when nothing is queued.
func (q *frontQueue) take(now time.Time, target, interval time.Duration) *packetFrame {
	q.mu.Lock()
	frame := q.next(now, target, interval)
	q.count.Store(int32(q.frames))
	q.mu.Unlock()
	return frame
}

// Wait for a packet. Reports false after close.
func (q *frontQueue) wait() bool {
	<-q.ready
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.closed
}

func (q *frontQueue) close() {
	q.mu.Lock()
	q.closed = true
	for i := range q.flows {
		for frame := q.flows[i].take(); frame != nil; frame = q.flows[i].take() {
			frame.release()
		}
		q.flows[i].listed = false
	}
	q.frames = 0
	q.count.Store(0)
	q.fresh, q.old = flowList{}, flowList{}
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// Set Congestion Experienced on a packet whose sender understands it.
func markCongestion(packet []byte) bool {
	if packet[1]&3 == 0 {
		return false
	}
	if packet[1]&3 != 3 {
		packet[1] |= 3
		ihl := int(packet[0]&15) * 4
		packet[10], packet[11] = 0, 0
		var sum uint32
		for i := 0; i+1 < ihl && i+1 < len(packet); i += 2 {
			sum += uint32(order.Uint16(packet[i:]))
		}
		for sum > 0xffff {
			sum = sum>>16 + sum&0xffff
		}
		order.PutUint16(packet[10:], ^uint16(sum))
	}
	return true
}
