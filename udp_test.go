package main

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/tls"
	"math"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

// A TLS connection pair over a pipe, with the ALPN lists of each end.
func tlsPair(t *testing.T, clientProtos, serverProtos []string) (*tls.Conn, *tls.Conn) {
	t.Helper()
	cc, sc := pair(t)
	cc.NextProtos, sc.NextProtos = clientProtos, serverProtos
	a, z := net.Pipe()
	t.Cleanup(func() { a.Close(); z.Close() })
	client, server := tls.Client(a, cc), tls.Server(z, sc)
	done := make(chan error, 1)
	go func() { done <- server.Handshake() }()
	if err := client.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return client, server
}

func TestDatagramKeys(t *testing.T) {
	client, server := tlsPair(t, protocols(), protocols())
	if client.ConnectionState().NegotiatedProtocol != datagramProtocol {
		t.Fatal("linkbond/5 not negotiated")
	}
	hello := []byte("0123456789abcdef\x00\x00\x00\x01")
	clientState, serverState := client.ConnectionState(), server.ConnectionState()
	cs, co, ct, err := deriveDatagramKeys(&clientState, hello, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	ss, so, st, err := deriveDatagramKeys(&serverState, hello, 0, true)
	if err != nil || ct != st {
		t.Fatal("ends derived different tokens", err)
	}
	for _, c := range []struct {
		token      uint64
		seal, open cipher.AEAD
	}{{ct, cs, so}, {st, ss, co}} {
		var buf [datagramMax]byte
		copy(buf[datagramHeader:], "frames")
		order.PutUint64(buf[:], c.token)
		order.PutUint64(buf[8:], 7)
		nonce := datagramNonce(7)
		sent := bytes.Clone(c.seal.Seal(buf[:datagramHeader], nonce[:], buf[datagramHeader:datagramHeader+6], buf[:datagramHeader]))
		plain, err := c.open.Open(nil, nonce[:], sent[datagramHeader:], sent[:datagramHeader])
		if err != nil || string(plain) != "frames" {
			t.Fatal("round trip failed", err)
		}
		// The packet number is authenticated: moving the ciphertext to another number fails.
		order.PutUint64(sent[8:], 8)
		nonce = datagramNonce(8)
		if _, err := c.open.Open(nil, nonce[:], sent[datagramHeader:], sent[:datagramHeader]); err == nil {
			t.Fatal("accepted a datagram under another packet number")
		}
	}
	// Each direction has its own key.
	var buf [datagramHeader + 16]byte
	nonce := datagramNonce(1)
	if _, err := so.Open(nil, nonce[:], cs.Seal(nil, nonce[:], nil, buf[:datagramHeader]), buf[:datagramHeader]); err != nil {
		t.Fatal(err)
	}
	if _, err := co.Open(nil, nonce[:], cs.Seal(nil, nonce[:], nil, buf[:datagramHeader]), buf[:datagramHeader]); err == nil {
		t.Fatal("both directions share a key")
	}
	// Another TLS connection gets other keys.
	other, _ := tlsPair(t, protocols(), protocols())
	otherState := other.ConnectionState()
	_, _, ot, _ := deriveDatagramKeys(&otherState, hello, 0, false)
	if ot == ct {
		t.Fatal("two connections share a token")
	}
}

// Both ends change keys at the same packet number, and a datagram from
// just before the change still opens after it.
func TestKeyGenerations(t *testing.T) {
	client, server := tlsPair(t, protocols(), protocols())
	hello := make([]byte, 20)
	sender := &datagramPath{state: client.ConnectionState(), hello: hello}
	receiver := &datagramPath{state: server.ConnectionState(), hello: hello, shared: &datagramServer{}}
	seal := func(pn uint64) []byte {
		var buf [datagramMax]byte
		copy(buf[datagramHeader:], "frames")
		return bytes.Clone(buf[:sender.sealDatagram(buf[:], datagramHeader+6, pn)])
	}
	open := func(datagram []byte) error {
		pn := order.Uint64(datagram[8:])
		nonce := datagramNonce(pn)
		_, err := receiver.opens.get(pn>>keyBits, receiver.openKey).Open(nil, nonce[:], datagram[datagramHeader:], datagram[:datagramHeader])
		return err
	}
	last, first := seal(1<<keyBits-1), seal(1<<keyBits)
	if err := open(first); err != nil {
		t.Fatal("the new generation does not open", err)
	}
	if err := open(last); err != nil {
		t.Fatal("a datagram from the previous generation no longer opens", err)
	}
	gen0, _ := sender.sealKey(0)
	gen1, _ := sender.sealKey(1)
	nonce := datagramNonce(1)
	if bytes.Equal(gen0.Seal(nil, nonce[:], nil, nil), gen1.Seal(nil, nonce[:], nil, nil)) {
		t.Fatal("two generations share a key")
	}
}

func TestReplayWindow(t *testing.T) {
	var w replayWindow
	for _, pn := range []uint64{1, 3, 2, 5000, 4990, 9000} {
		if !w.fresh(pn) {
			t.Fatalf("rejected new packet %d", pn)
		}
		w.mark(pn)
		if w.fresh(pn) {
			t.Fatalf("accepted packet %d twice", pn)
		}
	}
	if w.fresh(0) || w.fresh(4990) || w.fresh(9000-replaySize) {
		t.Fatal("accepted a packet outside the window")
	}
	if !w.fresh(8999) || !w.fresh(9000-replaySize+65) {
		t.Fatal("rejected a missing packet inside the window")
	}
	// Advancing reuses words without leaving old bits behind.
	w.mark(9000 + replaySize)
	if !w.fresh(9000 + replaySize - 1) {
		t.Fatal("a stale bit survived a jump")
	}
}

func TestAckRanges(t *testing.T) {
	var w replayWindow
	for pn := uint64(1); pn <= 300; pn++ {
		if pn%50 != 0 && (pn < 120 || pn > 190) {
			w.mark(pn)
		}
	}
	var list [ackRanges]ackRange
	ranges := w.ranges(list[:0])
	want := []ackRange{{251, 299}, {201, 249}, {191, 199}, {101, 119}, {51, 99}, {1, 49}}
	if len(ranges) != len(want) {
		t.Fatalf("got ranges %v", ranges)
	}
	for i := range want {
		if ranges[i] != want[i] {
			t.Fatalf("got ranges %v", ranges)
		}
	}
	frame := appendAck(nil, ranges, 297, 1500*time.Microsecond, 7)
	field := order.Uint16(frame)
	if field&0xf000 != udpAckFrame || int(field&0xfff) != len(frame)-header {
		t.Fatal("bad frame header")
	}
	a, ok := parseAck(order.Uint64(frame[2:]), frame[header:])
	if !ok || a.count != len(want) || a.newest != 297 || a.delay != 1500*time.Microsecond || a.arrived != 7 {
		t.Fatalf("parse failed: %+v", a)
	}
	for i := range want {
		if a.ranges[i] != want[i] {
			t.Fatalf("decoded %v", a.ranges[:a.count])
		}
	}
	// Ranges below packet 1 or overlapping ranges are malformed.
	bad := bytes.Clone(frame)
	order.PutUint16(bad[header+11:], 400)
	if _, ok := parseAck(299, bad[header:]); ok {
		t.Fatal("accepted a range below packet 1")
	}
	bad = bytes.Clone(frame)
	order.PutUint16(bad[header+13:], 0)
	if _, ok := parseAck(299, bad[header:]); ok {
		t.Fatal("accepted ranges without a gap")
	}
	// At most 16 ranges.
	w = replayWindow{}
	for pn := uint64(1); pn <= 100; pn += 2 {
		w.mark(pn)
	}
	if got := w.ranges(list[:0]); len(got) != ackRanges || got[0] != (ackRange{99, 99}) {
		t.Fatalf("got %v", got)
	}
}

// A sender path with no peer: datagrams are recorded and dropped.
func testSender(t *testing.T) (*bond, *datagramPath, *lane) {
	t.Helper()
	b := newBond(new(bytes.Buffer), false)
	l := &lane{queue: make(chan *packetFrame, 64), stats: &health{}, feedbackAt: time.Now()}
	b.lanes[1] = l
	b.active = 1
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	s := newDatagramServer(conn)
	c, _ := tlsPair(t, protocols(), protocols())
	p := &datagramPath{b: b, l: l, id: 1, state: c.ConnectionState(), hello: make([]byte, 20), shared: s, started: time.Now(), wake: make(chan struct{}, 1)}
	p.tx.ring = make([]sentPacket, sentRing)
	p.tx.lowest = 1
	p.tx.cc.reset(40*time.Millisecond, 0, 0)
	p.on.Store(true)
	l.udp = p
	return b, p, l
}

func stripedFrame(b *bond, l *lane, seq uint64) *packetFrame {
	f := getFrame(20)
	order.PutUint16(f.buf[:], dataStriped|20)
	order.PutUint64(f.buf[2:], seq)
	b.mu.Lock()
	l.account(f, time.Now())
	b.mu.Unlock()
	return f
}

func ackFor(t *testing.T, ranges []ackRange, newest uint64) (uint64, []byte) {
	t.Helper()
	frame := appendAck(nil, ranges, newest, 0, 0)
	return order.Uint64(frame[2:]), frame[header:]
}

func TestRACKLoss(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	for seq := uint64(1); seq <= 6; seq++ {
		if _, lost, ok := p.record(header+20, []*packetFrame{stripedFrame(b, l, seq)}, now); !ok || lost != nil {
			t.Fatal("record failed")
		}
	}
	// Packets 3 to 6 arrive: packet 1 has three later packets acknowledged, packet 2 only two... plus 4, 5, 6.
	largest, payload := ackFor(t, []ackRange{{3, 6}}, 6)
	p.onAck(largest, payload, now.Add(40*time.Millisecond))
	waitFor(t, func() bool { return len(l.queue) == 2 })
	for _, want := range []uint64{1, 2} {
		f := <-l.queue
		if seq := order.Uint64(f.buf[2:]); seq != want {
			t.Fatalf("resent %d, want %d", seq, want)
		}
		f.release()
	}
	b.mu.Lock()
	settled, assigned := l.acked, l.assigned
	b.mu.Unlock()
	// Four delivered and two lost confirm all six on this path; the resends are new assignments.
	if settled != 6*20 || assigned != 8*20 {
		t.Fatalf("confirmed %d of %d bytes", settled, assigned)
	}

	// A recent datagram waits for the time threshold before it counts as lost.
	pn, _, _ := p.record(header+20, []*packetFrame{stripedFrame(b, l, 7)}, now)
	p.record(header+20, []*packetFrame{stripedFrame(b, l, 8)}, now.Add(10*time.Millisecond))
	largest, payload = ackFor(t, []ackRange{{pn + 1, pn + 1}}, pn+1)
	p.onAck(largest, payload, now.Add(20*time.Millisecond))
	if len(l.queue) != 0 {
		t.Fatal("declared a datagram lost before its time")
	}
	p.tx.Lock()
	lost := p.detectLoss(now.Add(time.Second), nil)
	p.tx.Unlock()
	if len(lost) != 1 || order.Uint64(lost[0].buf[2:]) != 7 {
		t.Fatal("the time threshold did not mark the older datagram lost")
	}
	lost[0].release()
}

// A copy (unstriped frame) in a lost datagram is not resent.
func TestLostCopyNotResent(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	copyFrame := getFrame(20)
	order.PutUint16(copyFrame.buf[:], 20)
	p.record(header+20, []*packetFrame{copyFrame}, now)
	for seq := uint64(2); seq <= 5; seq++ {
		p.record(header+20, []*packetFrame{stripedFrame(b, l, seq)}, now)
	}
	largest, payload := ackFor(t, []ackRange{{2, 5}}, 5)
	p.onAck(largest, payload, now.Add(time.Millisecond))
	if len(l.queue) != 0 {
		t.Fatal("resent a copy")
	}
}

// A path that serves rate bytes per second through a FIFO queue with a 40 ms base round trip. The
// receiver's clock runs 12 seconds ahead.
type testLink struct {
	rate      float64
	known     float64                           // The flow's first rate. Zero starts from scratch.
	lossEvery int                               // Every lossEvery-th datagram is lost.
	lag       time.Duration                     // Like a cell tower, serve little more than the flow offers and take this long to follow it.
	deep      bool                              // Bonded mode.
	forward   func(time.Duration) time.Duration // Queueing delay from other traffic, or jitter.
	back      func(time.Duration) time.Duration
}

func (l testLink) run(seconds float64) *congestion {
	const size = 1410
	none := func(time.Duration) time.Duration { return 0 }
	if l.forward == nil {
		l.forward = none
	}
	if l.back == nil {
		l.back = none
	}
	c := congestion{deep: l.deep}
	c.reset(40*time.Millisecond, l.known, 0)
	start := time.Now()
	type flight struct {
		mark        deliveryMark
		arrive, ack time.Time
		n           int
		lost        bool
	}
	var queue []flight
	next, free, servedAt := start, start, start
	served := l.rate
	if l.lag > 0 {
		served = l.known
	}
	sent := 0
	end := start.Add(time.Duration(seconds * float64(time.Second)))
	for next.Before(end) {
		if len(queue) > 0 && !queue[0].ack.After(next) || float64(c.inflight) >= float64(c.credit(0)) {
			f := queue[0]
			queue = queue[1:]
			if f.lost {
				c.lose(size, f.mark.at)
			} else {
				c.ack(&f.mark, size, f.ack)
				if f.n%ackEvery == 0 {
					c.observe(f.ack, f.ack.Sub(f.mark.at), 0)
					c.oneWay(f.ack, int32((f.arrive.Sub(f.mark.at)+12*time.Second)/time.Microsecond))
				}
			}
			c.update(f.ack)
			next = later(next, f.ack)
			continue
		}
		var f flight
		c.sent(&f.mark, size, next)
		free = later(free, next).Add(time.Duration(size / served * float64(time.Second)))
		if l.lag > 0 {
			offered := min(l.rate, 1.1*c.pacing())
			served += (offered - served) * (1 - math.Exp(-next.Sub(servedAt).Seconds()/l.lag.Seconds()))
			servedAt = next
		}
		at := next.Sub(start)
		f.arrive = free.Add(20*time.Millisecond + l.forward(at))
		f.ack = f.arrive.Add(20*time.Millisecond + l.back(at))
		sent++
		f.n = sent
		f.lost = l.lossEvery > 0 && sent%l.lossEvery == 0
		queue = append(queue, f)
		next = next.Add(time.Duration(size / c.pacing() * float64(time.Second)))
	}
	return &c
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func TestCongestionBacksOffOnQueueNotLoss(t *testing.T) {
	const rate = 10e6
	after := func(d time.Duration) func(time.Duration) time.Duration {
		return func(at time.Duration) time.Duration {
			if at > time.Second {
				return d
			}
			return 0
		}
	}
	if c := (testLink{rate: rate}).run(3); c.bw < 0.85*rate || c.bw > 1.1*rate {
		t.Fatalf("clean path estimated at %.0f of %.0f bytes/s", c.bw, float64(rate))
	}
	if c := (testLink{rate: rate, lossEvery: 100}).run(3); c.bw < 0.85*rate {
		t.Fatalf("1%% random loss cut the rate to %.0f bytes/s", c.bw)
	}
	if c := (testLink{rate: rate}).run(3); c.rtt.srtt > 55*time.Millisecond {
		t.Fatalf("kept a queue: smoothed RTT %v on a 40 ms path", c.rtt.srtt)
	}
	// After a second, another flow holds 30 ms in the link's queue.
	if c := (testLink{rate: rate, forward: after(30 * time.Millisecond)}).run(2); c.bw > 0.5*rate {
		t.Fatalf("kept %.0f bytes/s with a standing queue", c.bw)
	}
	// A queue on the return path, as from a download beside an upload, is not ours to drain.
	if c := (testLink{rate: rate, back: after(30 * time.Millisecond)}).run(2); c.bw < 0.85*rate {
		t.Fatalf("a return path queue cut the rate to %.0f bytes/s", c.bw)
	}
	if c := (testLink{rate: rate, lossEvery: 3}).run(3); c.bw > 0.5*rate {
		t.Fatalf("kept %.0f bytes/s with a third of the datagrams lost", c.bw)
	}
}

// Delay measured on a T-Mobile 5G link without congestion: a level between 0 and 9 ms that lasts about
// a tenth of a second, a few milliseconds of radio schedule, and 18 ms more for 150 ms every 1.2 s.
func cellular(at time.Duration) time.Duration {
	level := uint32(at / (110 * time.Millisecond))
	slot := uint32(at / (3 * time.Millisecond))
	wait := time.Duration(level*2654435761>>16%10+slot*2654435761>>16%4) * time.Millisecond
	if at%(1200*time.Millisecond) > 1050*time.Millisecond {
		wait += 18 * time.Millisecond
	}
	return wait
}

func TestCongestionOnCellularJitter(t *testing.T) {
	for _, rate := range []float64{3e6, 10e6, 20e6} {
		if c := (testLink{rate: rate, forward: cellular}).run(4); float64(c.delivered) < 0.8*4*rate {
			t.Errorf("delivered %.1f of %.0f MB/s through jitter without congestion", float64(c.delivered)/4e6, rate/1e6)
		}
	}
	// A flow left at a sixth of the link's rate, as after a bad moment, finds the rest in two seconds.
	for _, rate := range []float64{3e6, 10e6, 20e6} {
		if c := (testLink{rate: rate, known: rate / 6, forward: cellular}).run(2); c.bw < 0.8*rate {
			t.Errorf("recovered to %.1f of %.0f MB/s in two seconds", c.bw/1e6, rate/1e6)
		}
	}
	// The tower takes a while to grant the airtime for a higher rate.
	for _, rate := range []float64{10e6, 22e6} {
		if c := (testLink{rate: rate, known: rate / 4, lag: 200 * time.Millisecond, deep: true, forward: cellular}).run(4); c.bw < 0.75*rate {
			t.Errorf("reached %.1f of %.0f MB/s on a link that grants capacity slowly", c.bw/1e6, rate/1e6)
		}
	}
	// Another flow's queue still shows above the jitter.
	busy := func(at time.Duration) time.Duration {
		if at > 2*time.Second {
			return cellular(at) + 60*time.Millisecond
		}
		return cellular(at)
	}
	if c := (testLink{rate: 10e6, forward: busy}).run(3.2); c.bw > 6e6 {
		t.Errorf("kept %.1f MB/s with a standing queue", c.bw/1e6)
	}
}

// A failing link must lower the rate at once, even while a probe runs.
func TestCongestionLossDuringProbe(t *testing.T) {
	c := (testLink{rate: 10e6, forward: cellular}).run(2)
	now := time.Now()
	c.phase, c.cycle, c.standing = ccCruise, 0, 0
	c.acked, c.lost, c.roundQueue = 70, 30, 0
	before := c.bw
	c.endRound(now)
	if c.bw > 0.9*before || c.cycle == 0 {
		t.Fatalf("kept %.0f of %.0f bytes/s and probed on through 30%% loss", c.bw, before)
	}
}

func TestPacing(t *testing.T) {
	p := &datagramPath{}
	p.pacing.Store(2e6)
	p.out = &datagramBatch{}
	start := time.Now()
	for range 100 {
		p.pace(1000)
	}
	// 100 kB at 2 MB/s is 50 ms, less the initial burst.
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond || elapsed > 200*time.Millisecond {
		t.Fatalf("paced 100 kB in %v", elapsed)
	}
}

// Two ends with a UDP socket on the loopback interface.
func datagramEnds(t *testing.T, serverProtos []string) (*bond, *bond, func(uint32) context.CancelFunc, func(byte)) {
	t.Helper()
	cc, sc := pair(t)
	sc.NextProtos = serverProtos
	client, lan := makeEnd(t, false)
	server, wan := makeEnd(t, true)
	udp, err := listenDatagrams(t.Context(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.conn.Close() })
	server.datagrams = udp
	go udp.run()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	address := udp.conn.LocalAddr().String()
	connect := func(id uint32) context.CancelFunc {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		c, err := net.Dial("tcp4", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		s, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		stats := &health{}
		dial := func() (*net.UDPConn, error) {
			conn, err := net.Dial("udp4", address)
			if err != nil {
				return nil, err
			}
			return conn.(*net.UDPConn), nil
		}
		go server.runLane(ctx, tls.Server(s, sc), 0, &health{}, nil)
		go client.runLane(ctx, tls.Client(c, cc), id, stats, dial)
		waitFor(t, stats.online.Load)
		return cancel
	}
	exchange := func(id byte) {
		t.Helper()
		packet := []byte{0x45, 0, 0, 20, 0, id, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1}
		reply := bytes.Clone(packet)
		copy(reply[12:16], packet[16:])
		copy(reply[16:], packet[12:16])
		lan.in <- packet
		wan.in <- reply
		for dev, want := range map[testTun][]byte{wan: packet, lan: reply} {
			select {
			case got := <-dev.out:
				if !bytes.Equal(got, want) {
					t.Fatal("duplicate or corrupted packet")
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("missing packet %d toward the %s", id, map[bool]string{true: "server", false: "client"}[dev == wan])
			}
		}
	}
	return client, server, connect, exchange
}

func carrying(b *bond) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, l := range b.lanes {
		if l.udp.carrying() {
			n++
		}
	}
	return n
}

func TestDatagramDelivery(t *testing.T) {
	client, server, connect, exchange := datagramEnds(t, protocols())
	connect(1)
	connect(2)
	waitFor(t, func() bool { return carrying(client) == 2 && carrying(server) == 2 })
	exchange(1)
	waitFor(t, func() bool { return client.duplicates.Load() == 1 && server.duplicates.Load() == 1 })
	waitFor(t, func() bool { active, pending := client.requestMode(true); return active && !pending })
	for id := byte(2); id <= 20; id++ {
		exchange(id)
	}
	// Every striped byte is confirmed by UDP acknowledgments, none by TCP receipts.
	for _, b := range []*bond{client, server} {
		waitFor(t, func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, l := range b.lanes {
				if l.acked != l.assigned || l.receipted != 0 {
					return false
				}
			}
			return true
		})
	}
}

// Mobile networks can carry as little as 1410 bytes. The server returns to the larger tunnel MTU for
// an older client, and a packet read before the change still arrives.
func TestTunnelMTU(t *testing.T) {
	if datagramMax+28 != 1410 {
		t.Fatalf("a full datagram takes %d bytes on the wire", datagramMax+28)
	}
	for _, c := range []struct {
		protos []string
		want   int64
	}{{protocols(), datagramMTU}, {[]string{protocol, legacyProtocol}, mtu}} {
		_, server, connect, _ := datagramEnds(t, c.protos)
		var size atomic.Int64
		server.resize = func(n int) { size.Store(int64(n)) }
		connect(1)
		if size.Load() != c.want {
			t.Fatalf("%s: tunnel MTU %d, want %d", c.protos[0], size.Load(), c.want)
		}
	}
	client, server, connect, exchange := datagramEnds(t, protocols())
	connect(1)
	waitFor(t, func() bool { return carrying(client) == 1 && carrying(server) == 1 })
	client.requestMode(true)
	waitFor(t, func() bool { active, pending := client.requestMode(true); return active && !pending })
	large := make([]byte, mtu)
	copy(large, []byte{0x45, 0, mtu >> 8, mtu & 0xff, 0, 1, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1})
	client.tun.(testTun).in <- large
	select {
	case got := <-server.tun.(testTun).out:
		if !bytes.Equal(got, large) {
			t.Fatal("corrupted the large packet")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lost the large packet")
	}
	exchange(2)
}

func TestTransportNegotiation(t *testing.T) {
	for _, tc := range []struct{ requested, server, want string }{
		{"auto", "server", "auto"}, {"tcp", "server", "tcp"},
		{"speed", "server", "speed"}, {"latency", "server", "latency"},
		{"speed", "auto", "auto"}, {"latency", "auto", "auto"},
		{"speed", "tcp", "tcp"}, {"latency", "tcp", "tcp"},
	} {
		client, server := tlsPair(t, transportProtocols(tc.requested), transportProtocols(tc.server))
		for _, conn := range []*tls.Conn{client, server} {
			if got := transportPolicy(conn.ConnectionState().NegotiatedProtocol); got != tc.want {
				t.Fatalf("%s with %s: got %s, want %s", tc.requested, tc.server, got, tc.want)
			}
		}
	}
	t.Setenv("LINKBOND_UDP", "0")
	for _, policy := range []string{"server", "auto", "speed", "latency"} {
		if got := transportProtocols(policy); len(got) != 2 || got[0] != protocol || got[1] != legacyProtocol {
			t.Fatalf("%s ignored LINKBOND_UDP=0: %v", policy, got)
		}
	}
}

func TestMixedVersions(t *testing.T) {
	for _, c := range []struct {
		name         string
		client, serv []string
	}{
		{"v4 server", protocols(), []string{protocol, legacyProtocol}},
		{"v4 client", []string{protocol, legacyProtocol}, protocols()},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, server := tlsPair(t, c.client, c.serv)
			if got := client.ConnectionState().NegotiatedProtocol; got != protocol || server.ConnectionState().NegotiatedProtocol != protocol {
				t.Fatalf("negotiated %q", got)
			}
		})
	}
	t.Run("lanes", func(t *testing.T) {
		client, server, connect, exchange := datagramEnds(t, []string{protocol, legacyProtocol})
		connect(1)
		exchange(1)
		time.Sleep(300 * time.Millisecond)
		if carrying(client)+carrying(server) != 0 {
			t.Fatal("a linkbond/4 peer carried data over UDP")
		}
		client.mu.Lock()
		defer client.mu.Unlock()
		for _, l := range client.lanes {
			if l.udp != nil {
				t.Fatal("opened UDP toward a linkbond/4 server")
			}
		}
	})
	t.Run("kill switch", func(t *testing.T) {
		t.Setenv("LINKBOND_UDP", "0")
		for _, p := range protocols() {
			if p == datagramProtocol {
				t.Fatal("LINKBOND_UDP=0 still offers linkbond/5")
			}
		}
	})
}

// Data returns to TCP when UDP goes silent while TCP still works, and the striped frames UDP still
// owed are resent.
func TestFallbackWhenSilent(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	for seq := uint64(1); seq <= 3; seq++ {
		p.record(header+20, []*packetFrame{stripedFrame(b, l, seq)}, now)
	}
	p.tick(now.Add(500 * time.Millisecond))
	if !p.carrying() {
		t.Fatal("fell back before a second of silence")
	}
	for len(l.queue) > 0 {
		(<-l.queue).release() // The probe timeout's resend.
	}
	p.tick(now.Add(1100 * time.Millisecond))
	if !p.carrying() {
		t.Fatal("left UDP while the TCP connection was silent too")
	}
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
	b.mu.Lock()
	l.feedbackAt = now.Add(time.Second) // A heartbeat over TCP.
	b.mu.Unlock()
	// The TCP connection may only have recovered first, so UDP gets one more try.
	p.tick(now.Add(1100 * time.Millisecond))
	p.tick(now.Add(1200 * time.Millisecond))
	if !p.carrying() {
		t.Fatal("left UDP without asking again after the link returned")
	}
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
	p.tick(now.Add(1500 * time.Millisecond))
	if p.carrying() {
		t.Fatal("still on UDP without an answer")
	}
	if l.udp.carrying() || len(l.queue) != 3 {
		t.Fatalf("resent %d of 3 frames", len(l.queue))
	}
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
	// The scheduler's TCP limits apply again.
	b.mu.Lock()
	credit := l.hasCredit(40*time.Millisecond, 0, true, false)
	b.mu.Unlock()
	if !credit {
		t.Fatal("no credit after fallback")
	}
	// A full-size probe reply validates again, but only after the retry delay.
	stamp := uint64(time.Since(p.started) - 40*time.Millisecond)
	p.onProbe(stamp, append([]byte{1}, make([]byte, datagramRoom-header-1)...), time.Now())
	if p.carrying() {
		t.Fatal("validated during the retry delay")
	}
	p.tx.Lock()
	p.tx.retryAt = time.Time{}
	p.tx.Unlock()
	p.onProbe(stamp, []byte{1}, time.Now())
	if p.carrying() {
		t.Fatal("a small probe reply validated the path")
	}
	p.onProbe(stamp, append([]byte{1}, make([]byte, datagramRoom-header-1)...), time.Now())
	if !p.carrying() {
		t.Fatal("did not return to UDP")
	}
}

// The server follows a client to a new address only for a datagram that
// authenticates and is newer than any before.
func TestRebindAfterAuthentication(t *testing.T) {
	client, server, connect, _ := datagramEnds(t, protocols())
	connect(1)
	waitFor(t, func() bool { return carrying(client) == 1 && carrying(server) == 1 })
	server.mu.Lock()
	sp := server.lanes[1].udp
	server.mu.Unlock()
	client.mu.Lock()
	cp := client.lanes[1].udp
	client.mu.Unlock()
	original := sp.peer.Load().addr

	// A captured datagram replayed from another address changes nothing.
	var buf [datagramMax]byte
	n := datagramHeader + header + 1
	order.PutUint16(buf[datagramHeader:], udpProbeFrame|1)
	pn := cp.pn.Add(1)
	cp.transmit(buf[:], n, pn, time.Now()) // Sent to the server as usual.
	time.Sleep(50 * time.Millisecond)
	replayed := bytes.Clone(buf[:n+datagramTag])
	elsewhere := datagramPeer{addr: netip.MustParseAddrPort("127.0.0.1:9")}
	sp.receive(replayed, elsewhere, time.Now())
	if sp.peer.Load().addr != original {
		t.Fatal("a replayed datagram moved the peer")
	}
	// A forged datagram with the right token does not either.
	forged := bytes.Clone(replayed)
	order.PutUint64(forged[8:], pn+100)
	sp.receive(forged, elsewhere, time.Now())
	if sp.peer.Load().addr != original {
		t.Fatal("an unauthenticated datagram moved the peer")
	}
	// A new authenticated datagram from another address does.
	moved, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close()
	pn = cp.pn.Add(1)
	order.PutUint64(buf[:], cp.token)
	order.PutUint64(buf[8:], pn)
	order.PutUint16(buf[datagramHeader:], udpProbeFrame|1)
	buf[datagramHeader+header] = 0
	sealed := buf[:cp.sealDatagram(buf[:], n, pn)]
	if _, err := moved.WriteTo(sealed, server.datagrams.conn.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return sp.peer.Load().addr == moved.LocalAddr().(*net.UDPAddr).AddrPort() })
	// The server's reply goes to the new address.
	moved.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := moved.ReadFrom(buf[:]); err != nil {
		t.Fatal("no reply at the new address", err)
	}
}

// A closed lane leaves no token on the server's socket.
func TestDatagramClose(t *testing.T) {
	client, server, connect, _ := datagramEnds(t, protocols())
	registered := func() int {
		server.datagrams.mu.RLock()
		defer server.datagrams.mu.RUnlock()
		return len(server.datagrams.paths)
	}
	drop := connect(1)
	connect(2)
	waitFor(t, func() bool { return carrying(client) == 2 && carrying(server) == 2 })
	if registered() != 2 {
		t.Fatalf("%d registered paths", registered())
	}
	drop()
	waitFor(t, func() bool { return registered() == 1 })
}

func TestTransportQueuePolicy(t *testing.T) {
	b, p, _ := testSender(t)
	defer p.close()
	p.tx.cc.jitter = 8000
	for _, tc := range []struct {
		protocol string
		mode     uint64
		want     time.Duration
	}{
		{datagramProtocol, 0, 32 * time.Millisecond}, {datagramProtocol, 1, 64 * time.Millisecond},
		{speedProtocol, 0, 64 * time.Millisecond}, {latencyProtocol, 1, 20 * time.Millisecond},
	} {
		p.state.NegotiatedProtocol, b.active = tc.protocol, tc.mode
		p.tick(time.Now())
		if got := p.tx.cc.queueLimit(); got != tc.want {
			t.Fatalf("%s mode %d: %v, want %v", tc.protocol, tc.mode, got, tc.want)
		}
	}
}

func TestBusyPathStall(t *testing.T) {
	_, p, _ := testSender(t)
	defer p.close()
	now := time.Now()
	for range 3 * ackEvery {
		p.record(header+100, nil, now)
	}
	if stalled, _ := p.stall(now.Add(55 * time.Millisecond)); stalled {
		t.Fatal("stalled during a normal round trip")
	}
	if stalled, _ := p.stall(now.Add(95 * time.Millisecond)); !stalled {
		t.Fatal("waited for a probe with three acknowledgment batches outstanding")
	}
	last := p.pn.Load()
	largest, payload := ackFor(t, []ackRange{{1, last}}, last)
	p.onAck(largest, payload, now.Add(100*time.Millisecond))
	if stalled, _ := p.stall(now.Add(300 * time.Millisecond)); stalled {
		t.Fatal("stalled after all data arrived")
	}
}

// A lost last datagram is not a stall: the probe after the probe timeout
// gets an answer. Only when that probe goes unanswered for a round trip
// does the path count as stalled.
func TestTailLossIsNotStall(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	p.record(header+20, []*packetFrame{stripedFrame(b, l, 1)}, now)
	if stalled, _ := p.stall(now.Add(120 * time.Millisecond)); stalled {
		t.Fatal("stalled before a probe timeout")
	}
	p.tick(now.Add(150 * time.Millisecond)) // Probe timeout: 40 + 80 + 2 x 10 ms.
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
	if stalled, _ := p.stall(now.Add(160 * time.Millisecond)); stalled {
		t.Fatal("stalled before the probe could be answered")
	}
	if stalled, _ := p.stall(now.Add(230 * time.Millisecond)); !stalled {
		t.Fatal("not stalled after the probe went unanswered")
	}
	// The probe's acknowledgment shows the first datagram lost and ends the stall.
	sent := p.pn.Load()
	largest, payload := ackFor(t, []ackRange{{sent, sent}}, sent)
	p.onAck(largest, payload, now.Add(240*time.Millisecond))
	if stalled, _ := p.stall(now.Add(250 * time.Millisecond)); stalled {
		t.Fatal("still stalled after an acknowledgment")
	}
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
}

// A resend is accounted for before its queue owns it, and a full queue
// takes nothing.
func TestResendOwnership(t *testing.T) {
	b, _, l := testSender(t)
	other := &lane{queue: make(chan *packetFrame, 1), stats: &health{}, feedbackAt: time.Now()}
	b.lanes[2] = other
	l.feedbackAt = time.Time{} // Only the other lane is available.
	first, second := getFrame(100), getFrame(100)
	for _, f := range []*packetFrame{first, second} {
		order.PutUint16(f.buf[:], dataStriped|100)
	}
	b.mu.Lock()
	b.resend([]*packetFrame{first, second}, time.Now())
	b.mu.Unlock()
	if len(other.queue) != 1 || other.assigned != 100 || other.pending.used != 1 {
		t.Fatal("expected one resend, accounted once")
	}
	if first.refs.Load() != 2 {
		t.Fatal("the queue and the retry window should each hold the resent frame")
	}
	(<-other.queue).release()
	other.pending.clear()
}

// A full window cannot hold the writer once the lane's session is over.
func TestWaitEndsWithSession(t *testing.T) {
	_, p, _ := testSender(t)
	ctx, cancel := context.WithCancel(t.Context())
	p.ctx = ctx
	p.tx.cc.inflight = 1 << 30
	done := make(chan struct{})
	go func() {
		p.wait()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("returned with a full window")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the writer kept waiting after the session ended")
	}
}

// After a stall, losses from the outage do not lower the rate, and startup
// finds the capacity again within a few rounds.
func TestRecoveryAfterOutage(t *testing.T) {
	var c congestion
	c.reset(40*time.Millisecond, 10e6, 0)
	now := time.Now()
	c.stalled(now)
	c.stalled(now.Add(time.Second))
	if !c.outageSince.Equal(now) || c.before != 10e6 {
		t.Fatal("expected the first stall and the rate before it")
	}
	sent := now.Add(500 * time.Millisecond)
	back := now.Add(3 * time.Second)
	c.recovered(back)
	c.lose(1400, sent)
	if c.lost != 0 || c.phase != ccStartup || !c.outageSince.IsZero() {
		t.Fatal("counted an outage loss as congestion or did not restart the search")
	}
	c.lose(1400, back.Add(time.Millisecond))
	if c.lost != 1 {
		t.Fatal("ignored a loss after recovery")
	}
}

// Rounds of heavy loss lower the rate; once they stop, startup searches again.
func TestRecoveryAfterLossyRounds(t *testing.T) {
	var c congestion
	c.reset(40*time.Millisecond, 10e6, 0)
	c.phase, c.cycle = ccCruise, 2
	now := time.Now()
	for range 4 {
		c.acked, c.lost = 7, 3
		c.endRound(now)
	}
	if c.bw >= 0.6e7 || c.before != 10e6 {
		t.Fatalf("expected four backoffs from 10 MB/s, got %.0f", c.bw)
	}
	c.acked, c.lost = 10, 0
	c.endRound(now)
	if c.phase != ccStartup || c.before != 0 {
		t.Fatal("did not search again once the loss stopped")
	}
}

// A steady stream to a path that stopped answering still reaches a probe
// timeout and a stall, as pings in Redundant mode do.
func TestSteadySendsStillStall(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	var stalledAt time.Duration
	for at := time.Duration(0); at <= time.Second; at += 20 * time.Millisecond {
		f := getFrame(64)
		order.PutUint16(f.buf[:], 64)
		p.record(header+64, []*packetFrame{f}, now.Add(at))
		p.tick(now.Add(at))
		for len(l.queue) > 0 {
			(<-l.queue).release()
		}
		if stalled, _ := p.stall(now.Add(at)); stalled {
			stalledAt = at
			break
		}
	}
	if stalledAt == 0 || stalledAt > 400*time.Millisecond {
		t.Fatalf("expected a stall within 400 ms of the last acknowledgment, got %v", stalledAt)
	}
	_ = b
}

// A copy that only one path carried is resent when its datagram is lost,
// without being accounted for. A copy that several paths carried is not.
func TestLoneCopyIsResent(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	spare := &lane{queue: make(chan *packetFrame, 8), stats: &health{tier: secondary}, feedbackAt: now}
	b.lanes[2] = spare
	send := func(solo bool) uint64 {
		f := getFrame(64)
		order.PutUint16(f.buf[:], 64)
		f.solo, f.at = solo, now
		pn, _, _ := p.record(header+64, []*packetFrame{f}, now)
		return pn
	}
	send(true)
	send(false)
	for range 3 {
		send(false)
	}
	largest, payload := ackFor(t, []ackRange{{3, 5}}, 5)
	p.onAck(largest, payload, now.Add(40*time.Millisecond))
	if len(l.queue) != 1 || l.assigned != 0 || l.pending.used != 0 {
		t.Fatalf("expected only the lone copy, unaccounted: %d queued, %d assigned", len(l.queue), l.assigned)
	}
	if f := <-l.queue; f.refs.Load() != 1 {
		t.Fatal("the resend kept an extra reference")
	} else {
		f.release()
	}
	if len(spare.queue) != 0 {
		t.Fatal("a healthy primary let secondary carry the resend")
	}
	old := getFrame(64)
	old.at = now.Add(-2 * time.Second)
	b.mu.Lock()
	b.resend([]*packetFrame{old}, now)
	b.mu.Unlock()
	if len(l.queue) != 0 {
		t.Fatal("resent a copy older than a second")
	}
}

// Loss above one datagram in fifty admits Secondary, above one in ten Backup.
func TestDatagramLossAdmitsNextPriority(t *testing.T) {
	b, p, l := testSender(t)
	now := time.Now()
	spare := &lane{queue: make(chan *packetFrame, 8), stats: &health{tier: backup}, feedbackAt: now}
	b.lanes[2] = spare
	tier := func(at time.Duration, sends, losses uint64) linkTier {
		p.tx.sends, p.tx.losses = p.tx.sends+sends, p.tx.losses+losses
		now := now.Add(at)
		l.feedbackAt, l.kernel.lossAt = now, now
		l.kernel.lossy, l.kernel.failing, _ = p.health(now)
		return b.trafficTier(now)
	}
	p.tx.lossAt = now
	if tier(300*time.Millisecond, 1000, 10) != primary {
		t.Fatal("one datagram in a hundred opened the next priority")
	}
	if tier(600*time.Millisecond, 100, 5) != secondary {
		t.Fatal("five losses in a hundred should admit secondary and keep backup out")
	}
	if tier(900*time.Millisecond, 12, 4) != backup {
		t.Fatal("four losses in twelve should admit backup")
	}
	if tier(1200*time.Millisecond, 12, 0) != backup {
		t.Fatal("one clean quarter second ended the state")
	}
	if tier(3500*time.Millisecond, 100, 0) != primary {
		t.Fatal("did not return to primary after the loss stopped")
	}
}
