package main

import (
	"testing"
	"time"
)

func queued(port byte, size int, ecn byte) *packetFrame {
	frame := getFrame(size)
	p := frame.buf[header : header+size]
	clear(p)
	copy(p, []byte{0x45, ecn, byte(size >> 8), byte(size), 0, 0, 0, 0, 64, 17, 0, 0, 10, 0, 0, 1, 1, 1, 1, 1, 0, port, 0, 53})
	return frame
}

func TestFlowQueue(t *testing.T) {
	q := &frontQueue{ready: make(chan struct{}, 1)}
	now := time.Now()
	for range 40 {
		frame := queued(1, 1200, 0)
		q.note(frame, now)
		q.push(frame)
	}
	small := queued(2, 100, 0)
	q.note(small, now)
	q.push(small)
	if !small.thin || q.flows[flowHash(small.buf[header:header+100])%flowBuckets].head != small {
		t.Fatal("did not track a low-rate flow separately")
	}
	bulk := queued(1, 1200, 0)
	q.note(bulk, now)
	if bulk.thin {
		t.Fatal("copied a flow that already sent 48 KB in this window")
	}
	bulk.release()
	// The backlog gets one quantum, then the new flow goes ahead of the rest.
	found := false
	for range 3 {
		frame := q.take(now, codelTarget, codelInterval)
		found = found || frame == small
		frame.release()
	}
	if !found {
		t.Fatal("a new flow waited behind a backlog")
	}
	// A standing queue drops once after one interval, then at a growing rate.
	late, drops := now, 0
	for range 38 {
		late = late.Add(40 * time.Millisecond)
		before := q.frames
		if frame := q.take(late, codelTarget, codelInterval); frame != nil {
			frame.release()
			drops += before - q.frames - 1
		}
	}
	if drops < 2 || drops > 20 || q.frames != 0 || q.count.Load() != 0 {
		t.Fatalf("expected some drops from a standing queue, got %d with %d left", drops, q.frames)
	}
	for range queueLimit + 1 {
		q.push(queued(3, 100, 0))
	}
	if q.frames > queueLimit {
		t.Fatal("exceeded the queue limit")
	}
	q.close()
	if q.frames != 0 || q.wait() {
		t.Fatal("close left packets or a waiting sender")
	}
}

func TestCongestionMark(t *testing.T) {
	plain, capable := queued(1, 100, 0), queued(1, 100, 2)
	defer plain.release()
	defer capable.release()
	p := capable.buf[header : header+100]
	if markCongestion(plain.buf[header:header+100]) || !markCongestion(p) || p[1]&3 != 3 {
		t.Fatal("marked a packet that cannot carry the mark, or dropped one that can")
	}
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(order.Uint16(p[i:]))
	}
	if sum = sum>>16 + sum&0xffff; uint16(sum) != 0xffff {
		t.Fatal("left a wrong header checksum")
	}
}

func TestCodelRecovers(t *testing.T) {
	var c codel
	now := time.Now()
	if c.drop(now, time.Second, codelTarget, codelInterval, false) {
		t.Fatal("dropped the last packet in a queue")
	}
	c.drop(now, time.Second, codelTarget, codelInterval, true)
	if !c.drop(now.Add(codelInterval), time.Second, codelTarget, codelInterval, true) {
		t.Fatal("kept a packet after a full interval above the target")
	}
	if c.drop(now.Add(codelInterval+time.Millisecond), time.Millisecond, codelTarget, codelInterval, true) || c.dropping {
		t.Fatal("kept dropping after the queue cleared")
	}
}
