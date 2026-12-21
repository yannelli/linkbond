package main

import (
	"bytes"
	"crypto/tls"
	"net"
	"testing"
	"time"
)

func TestAdaptiveDelivery(t *testing.T) {
	b := newBond(nil, true)
	fast := &lane{queue: make(chan *packetFrame, 1), stats: &health{}}
	slow := &lane{queue: make(chan *packetFrame, 1), stats: &health{}}
	b.lanes[1], b.lanes[2] = fast, slow
	for id, l := range b.lanes {
		if _, err := b.feedback(id, l, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 100; i++ {
		b.mu.Lock()
		b.stripe(getFrame(1000), true)
		b.mu.Unlock()
		select {
		case frame := <-fast.queue:
			frame.release()
		case frame := <-slow.queue:
			frame.release()
		default:
			t.Fatal("missing frame")
		}
		if i%4 == 3 {
			if _, err := b.feedback(1, fast, 1, fast.assigned); err != nil {
				t.Fatal(err)
			}
		}
	}
	if slow.assigned == 0 || fast.assigned <= slow.assigned || fast.assigned+slow.assigned != 100000 {
		t.Fatalf("expected distinct traffic weighted by delivery: fast=%d slow=%d", fast.assigned, slow.assigned)
	}
	fast.feedbackAt = time.Now().Add(-3 * time.Second)
	if b.choosePath(time.Now()) != slow {
		t.Fatal("kept sending on an unresponsive path")
	}
	if _, err := b.feedback(2, slow, 2, slow.assigned); err != nil {
		t.Fatal(err)
	}
	if mode, err := b.feedback(1, fast, 1, fast.assigned); err != nil || mode != 2 {
		t.Fatal("a late probe reversed a newer mode change")
	}
	if _, err := b.feedback(1, fast, 3, fast.assigned+1); err == nil {
		t.Fatal("accepted a receipt for unsent bytes")
	}
}

func TestPathDelayAtMeasuredRate(t *testing.T) {
	b := newBond(nil, true)
	now := time.Now()
	for id, rtt := range []time.Duration{8 * time.Millisecond, 80 * time.Millisecond} {
		l := &lane{queue: make(chan *packetFrame, 1), stats: &health{}, feedbackAt: now}
		l.stats.rtt.Store(int64(rtt))
		b.lanes[uint32(id+1)] = l
	}
	fast, slow := b.lanes[1], b.lanes[2]
	fast.assigned = 100000
	if b.choosePath(now) != slow {
		t.Fatal("idle path did not take backlog")
	}
	b.rate.observe(now, 0, true)
	b.rate.observe(now.Add(40*time.Millisecond), 400000, true)
	if b.choosePath(now) != fast {
		t.Fatal("ignored faster delivery during path delay")
	}
	fast.assigned = 500000
	if b.choosePath(now) != slow {
		t.Fatal("failed to spread a large backlog")
	}
}

func TestHighDelayDownload(t *testing.T) {
	now := time.Now()
	b := newBond(nil, true)
	for i, rtt := range []time.Duration{100 * time.Millisecond, 130 * time.Millisecond} {
		l := &lane{stats: &health{}, queue: make(chan *packetFrame, 1), feedbackAt: now}
		l.stats.rtt.Store(int64(rtt))
		b.lanes[uint32(i)] = l
	}
	fast, slow := b.lanes[0], b.lanes[1]
	fast.rate.perMS, slow.rate.perMS = 18000, 6000
	if b.choosePath(now) != fast {
		t.Fatal("idle download did not start on the lower delay path")
	}
	fast.assigned = 900000
	if b.choosePath(now) != slow {
		t.Fatal("second link idle until a full round trip was outstanding")
	}
	slow.assigned = 900000
	if b.choosePath(now) != fast {
		t.Fatal("did not return traffic to the lower delay path")
	}
	fast.assigned = 2200000
	if b.choosePath(now) != fast {
		t.Fatal("no room to increase delivery on a high bandwidth path")
	}
	fast.assigned = 2600000
	slow.assigned = 1300000
	if b.choosePath(now) != nil {
		t.Fatal("high bandwidth paths admitted an unbounded backlog")
	}
}

func TestUnequalPathBacklog(t *testing.T) {
	now := time.Now()
	b := newBond(nil, true)
	for id := uint32(1); id <= 2; id++ {
		l := &lane{stats: &health{}, queue: make(chan *packetFrame, 1), feedbackAt: now, progressAt: now}
		l.stats.rtt.Store(int64(70 * time.Millisecond))
		b.lanes[id] = l
	}
	fast, slow := b.lanes[1], b.lanes[2]
	fast.rate.perMS, slow.rate.perMS = 2500, 500
	fast.assigned, slow.assigned = 200000, 45000
	if b.choosePath(now) != fast {
		t.Fatal("overestimated a low-rate path's delivery speed")
	}
	fast.assigned = 300000
	if b.choosePath(now) != slow {
		t.Fatal("slow path did not take available traffic")
	}
	slow.assigned = 60000
	if b.choosePath(now) != nil {
		t.Fatal("queued more than a round trip plus one receipt on the slow path")
	}
	slow.rate.perMS = 0
	slow.stats.rtt.Store(int64(110 * time.Millisecond))
	if b.choosePath(now) != nil {
		t.Fatal("overfilled an unmeasured high-latency path")
	}
	fast.feedbackAt = now.Add(-3 * time.Second)
	if b.choosePath(now) != slow {
		t.Fatal("kept the smaller queue after losing the fast path")
	}
}

func TestOnlyPathStillNeedsCreditAndProgress(t *testing.T) {
	b := newBond(nil, false)
	now := time.Now()
	l := &lane{stats: &health{tier: backup}, queue: make(chan *packetFrame, 1), feedbackAt: now, progressAt: now}
	b.lanes[1] = l
	if b.choosePath(now) != l {
		t.Fatal("only path did not take over")
	}
	l.queue <- getFrame(100)
	if b.choosePath(now) != nil {
		t.Fatal("selected a full queue")
	}
	(<-l.queue).release()
	l.assigned = 256 << 10
	if b.choosePath(now) != nil {
		t.Fatal("exceeded the single path credit limit")
	}
	l.acked = l.assigned - receiptBytes
	if b.choosePath(now) != l || b.choosePath(now.Add(time.Second)) != nil {
		t.Fatal("failed to distinguish progress from a stall")
	}
	l.acked = l.assigned
	if b.choosePath(now.Add(3*time.Second)) != nil {
		t.Fatal("selected a path with stale feedback")
	}
}

func TestPathCreditsAndRecovery(t *testing.T) {
	now := time.Now()
	b := newBond(nil, true)
	for id := uint32(1); id <= 2; id++ {
		l := &lane{stats: &health{}, queue: make(chan *packetFrame, 1), feedbackAt: now, progressAt: now}
		l.stats.rtt.Store(int64(10 * time.Millisecond))
		b.lanes[id] = l
	}
	fast, slow := b.lanes[1], b.lanes[2]
	fast.rate.perMS, slow.rate.perMS = 10000, 1000
	fast.assigned, slow.assigned = 120000, 60000
	if b.choosePath(now) != fast {
		t.Fatal("compared bytes instead of estimated queue delay")
	}
	fast.progressAt = now.Add(-time.Second)
	if b.choosePath(now) != slow {
		t.Fatal("fresh heartbeat hid stalled data")
	}
	slow.assigned = 1 << 20
	if b.choosePath(now) != nil {
		t.Fatal("unbounded socket backlog")
	}
	if _, err := b.feedback(1, fast, 1, fast.assigned); err != nil || b.choosePath(time.Now()) != fast {
		t.Fatal("receipt did not restore the recovered path")
	}
}

// An inner TCP segment with one byte of payload.
func innerSegment(port byte, seq uint32, flags byte) []byte {
	payload := 0
	if flags&0x18 == 0x18 {
		payload = 1
	}
	p := make([]byte, 40+payload)
	copy(p, []byte{0x45, 0, 0, byte(len(p)), 0, 0, 0, 0, 64, 6, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1})
	p[21], p[23] = port, 80
	order.PutUint32(p[24:], seq)
	p[32], p[33] = 5<<4, flags
	return p
}

func TestStripedOrderAndLoss(t *testing.T) {
	b, dev := makeEnd(t, true)
	l := &lane{stats: &health{}}
	b.attach(1, [16]byte{1}, l)
	send := func(seq uint64, packet []byte) {
		t.Helper()
		if err := deliverOne(b, 1, l, seq, packet, true); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(reason string, want ...[]byte) {
		t.Helper()
		for _, packet := range want {
			select {
			case got := <-dev.out:
				if !bytes.Equal(got, packet) {
					t.Fatalf("%s: got %v, want %v", reason, got[20:], packet[20:])
				}
			case <-time.After(time.Second):
				t.Fatalf("%s: unbounded wait", reason)
			}
		}
		if len(dev.out) > 0 {
			t.Fatalf("%s: wrote a packet early", reason)
		}
	}
	const data, ack = 0x18, 0x10
	one, two, four := innerSegment(1, 1, data), innerSegment(1, 2, data), innerSegment(1, 4, data)
	send(2, two)
	expect("a segment ahead of the tunnel sequence waits")
	send(1, one)
	send(2, two)
	expect("the gap closed", one, two)
	send(4, four)
	expect("a lost packet delays its connection for a bounded time", four)

	// Tunnel sequence 5 never arrives.
	other, later := innerSegment(2, 1, data), innerSegment(2, 2, data)
	send(6, other)
	expect("a connection seen for the first time waits for the tunnel sequence")
	expect("and is released when the wait ends", other)

	// Tunnel sequence 7 is late. Connection 1 expects inner sequence 5 next.
	send(8, innerSegment(1, 9, ack))
	expect("an acknowledgment needs no order", innerSegment(1, 9, ack))
	send(9, later)
	expect("a connection in order does not wait for another connection's gap", later)
	five, six := innerSegment(1, 5, data), innerSegment(1, 6, data)
	send(10, six)
	expect("a connection with a hole waits")
	send(12, five)
	expect("the hole closed before the tunnel sequence did", five, six)
	send(7, innerSegment(3, 1, data))
	send(11, innerSegment(3, 2, data))
	send(13, innerSegment(3, 3, data))
	expect("slots written early do not hold up the tunnel sequence",
		innerSegment(3, 1, data), innerSegment(3, 2, data), innerSegment(3, 3, data))
}

func TestDeliveryEstimate(t *testing.T) {
	var r deliveryRate
	now := time.Now()
	r.observe(now, 0, true)
	step := func(bytes uint64, pressed bool) {
		now = now.Add(40 * time.Millisecond)
		r.observe(now, bytes, pressed)
	}
	step(400000, true)
	step(40000, false)
	if r.perMS != 10000 {
		t.Fatal("a sample without full demand lowered the estimate")
	}
	step(200000, true)
	lowered := r.perMS
	if lowered >= 10000 {
		t.Fatal("a slower path under full demand kept its old estimate")
	}
	step(600000, false)
	if r.perMS != 15000 {
		t.Fatal("a faster sample did not raise the estimate")
	}
	now = now.Add(6 * time.Second)
	r.observe(now, 0, false)
	step(40000, false)
	if r.perMS >= 15000 {
		t.Fatal("an estimate without full demand for five seconds never aged")
	}
}

func TestReconnectKeepsEstimate(t *testing.T) {
	b := newBond(nil, false)
	peer := [16]byte{1}
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	first := &lane{conn: tls.Client(a, &tls.Config{}), stats: &health{}, queue: make(chan *packetFrame, 1)}
	b.attach(7, peer, first)
	first.rate.perMS, first.baseRTT = 9000, 40*time.Millisecond
	b.detach(7, first)
	again := &lane{conn: tls.Client(a, &tls.Config{}), stats: &health{}, queue: make(chan *packetFrame, 1)}
	b.attach(7, peer, again)
	if again.rate.perMS != 9000 || again.baseRTT != 40*time.Millisecond {
		t.Fatal("a reconnected path forgot its rate")
	}
	b.detach(7, again)
	other := &lane{conn: tls.Client(a, &tls.Config{}), stats: &health{}, queue: make(chan *packetFrame, 1)}
	b.attach(7, [16]byte{2}, other)
	if other.rate.perMS != 0 {
		t.Fatal("carried an estimate into a new session")
	}
}
