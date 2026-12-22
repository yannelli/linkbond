package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	var w window
	for _, s := range []uint64{3, 1, 2, 65539, 65538} {
		if !w.accept(s) || w.accept(s) {
			t.Fatalf("sequence %d not delivered exactly once", s)
		}
	}
	if w.accept(0) || w.accept(3) {
		t.Fatal("accepted expired sequence")
	}
}

type testTun struct{ in, out chan []byte }

func (t testTun) Read(buf []byte) (int, error) {
	packet, ok := <-t.in
	if !ok {
		return 0, io.EOF
	}
	return copy(buf, packet), nil
}
func (t testTun) Write(buf []byte) (int, error) { t.out <- bytes.Clone(buf); return len(buf), nil }

// Deliver one packet as a path does at the end of a burst.
func deliverOne(b *bond, id uint32, l *lane, seq uint64, packet []byte, striped bool) error {
	in := new(inbound)
	if err := b.receive(id, l, seq, packet, striped, in, true); err != nil {
		return err
	}
	return b.deliver(id, l, in)
}

func makeEnd(t *testing.T, server bool) (*bond, testTun) {
	dev := testTun{make(chan []byte, 4), make(chan []byte, 8)}
	b := newBond(dev, server)
	go b.sendPackets()
	t.Cleanup(func() { close(dev.in) })
	return b, dev
}
func pair(t *testing.T) (*tls.Config, *tls.Config) {
	client, server := t.TempDir(), t.TempDir()
	for _, d := range []string{client, server} {
		if err := generate(d); err != nil {
			t.Fatal(err)
		}
	}
	for a, b := range map[string]string{client: server, server: client} {
		pem, err := os.ReadFile(filepath.Join(a, "local.pem"))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(b, "peer.pem"), pem, 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := identity(client, "peer.pem", false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := identity(server, "peer.pem", true)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for !done() {
		if time.Now().After(end) {
			t.Fatal("condition timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFilteredPacketDoesNotCreateSequenceGap(t *testing.T) {
	b, tun := makeEnd(t, false)
	l := &lane{queue: make(chan *packetFrame, 2), stats: &health{}, feedbackAt: time.Now()}
	b.lanes[1] = l
	b.active = 1
	packet := []byte{0x45, 0, 0, 20, 0, 0, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 224, 0, 0, 251}
	tun.in <- bytes.Clone(packet)
	copy(packet[16:], []byte{1, 1, 1, 1})
	tun.in <- packet
	select {
	case frame := <-l.queue:
		defer frame.release()
		if !bytes.Equal(frame.bytes()[header:], packet) || order.Uint64(frame.buf[2:]) != 1 {
			t.Fatal("unroutable packet consumed the first sequence number")
		}
	case <-time.After(time.Second):
		t.Fatal("missing valid packet after a filtered packet")
	}
}

func TestResponsiveCopyCannotPaceFastPath(t *testing.T) {
	b, tun := makeEnd(t, false)
	now := time.Now()
	fast := &lane{queue: make(chan *packetFrame, 4), stats: &health{}, feedbackAt: now}
	slow := &lane{queue: make(chan *packetFrame, 1), stats: &health{}, feedbackAt: now}
	b.lanes[1], b.lanes[2] = fast, slow
	packet := []byte{0x45, 0, 0, 20, 0, 0, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1}
	for range 3 {
		tun.in <- packet
	}
	deadline := time.After(queueWait / 2)
	for range 3 {
		select {
		case frame := <-fast.queue:
			frame.release()
		case <-deadline:
			t.Fatal("a responsive but full copy queue paced the fast link")
		}
	}
	waitFor(t, func() bool { return slow.stats.drops.Load() == 2 })
	b.mu.Lock()
	delete(b.lanes, 1)
	b.mu.Unlock()
	tun.in <- packet
	waitFor(t, func() bool { return b.tx.Load() == 4*uint64(len(packet)) })
	(<-slow.queue).release()
	select {
	case frame := <-slow.queue:
		frame.release()
	case <-time.After(time.Second):
		t.Fatal("skipped the only remaining copy")
	}
}

func TestBusyAndStalledPaths(t *testing.T) {
	b, tun := makeEnd(t, false)
	fast := &lane{queue: make(chan *packetFrame, 2), stats: &health{}}
	slow := &lane{queue: make(chan *packetFrame, 2), stats: &health{}}
	b.lanes[1], b.lanes[2] = fast, slow
	send := func() {
		t.Helper()
		tun.in <- []byte{0x45, 0, 0, 20, 0, 0, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1}
		select {
		case frame := <-fast.queue:
			frame.release()
		case <-time.After(time.Second):
			t.Fatal("fast path blocked")
		}
	}
	send()
	send()
	send()
	(<-slow.queue).release()
	waitFor(t, func() bool { return len(slow.queue) == 2 })
	if slow.stats.drops.Load() != 0 {
		t.Fatal("dropped a copy while the busy path was draining")
	}
	send()
	send()
	waitFor(t, func() bool { return slow.stats.drops.Load() == 2 })
	(<-slow.queue).release()
	(<-slow.queue).release()
	send()
	waitFor(t, func() bool { return len(slow.queue) == 1 })
	frame := <-slow.queue
	defer frame.release()
	if seq := order.Uint64(frame.buf[2:header]); seq != 6 {
		t.Fatalf("expected the latest copy after recovery, got %d", seq)
	}
}

func connectedEnds(t *testing.T) (*bond, *bond, func(uint32) (context.CancelFunc, *health), func(byte)) {
	t.Helper()
	cc, sc := pair(t)
	client, lan := makeEnd(t, false)
	server, wan := makeEnd(t, true)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	connect := func(id uint32) (context.CancelFunc, *health) {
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
		go server.runLane(ctx, tls.Server(s, sc), 0, &health{}, nil)
		go client.runLane(ctx, tls.Client(c, cc), id, stats, nil)
		waitFor(t, stats.online.Load)
		return cancel, stats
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
				t.Fatal("missing packet")
			}
		}
	}
	t.Cleanup(func() {
		if len(lan.out)+len(wan.out) > 0 {
			t.Error("duplicate delivered")
		}
	})
	return client, server, connect, exchange
}

func TestRedundantDelivery(t *testing.T) {
	client, server, connect, exchange := connectedEnds(t)
	drop, first := connect(1)
	_, second := connect(2)
	first.drops.Add(2)
	server.mu.Lock()
	server.lanes[1].stats.drops.Add(3)
	server.mu.Unlock()
	exchange(1)
	waitFor(t, func() bool { return client.duplicates.Load() == 1 && server.duplicates.Load() == 1 })
	waitFor(t, func() bool { return first.drops.Load() == 5 })
	if second.drops.Load() != 0 {
		t.Fatal("counted skipped copies on the wrong path")
	}
	drop()
	waitFor(t, func() bool { client.mu.Lock(); defer client.mu.Unlock(); return len(client.lanes) == 1 })
	exchange(2)
	connect(1)
	exchange(3)
	waitFor(t, func() bool { return client.duplicates.Load() >= 2 && server.duplicates.Load() >= 2 })
}

func TestLiveModeChange(t *testing.T) {
	client, server, connect, exchange := connectedEnds(t)
	drop, first := connect(1)
	_, second := connect(2)
	exchange(1)
	waitFor(t, func() bool { return client.duplicates.Load() == 1 && server.duplicates.Load() == 1 })
	if active, pending := client.requestMode(true); active || !pending {
		t.Fatal("reported bonded mode before confirmation")
	}
	waitFor(t, func() bool { active, pending := client.requestMode(true); return active && !pending })
	for id := byte(2); id <= 12; id++ {
		exchange(id)
	}
	// Disconnect only after the receipts arrive. Losing an unconfirmed stripe
	// deliberately causes a retry on the remaining path.
	for _, b := range []*bond{client, server} {
		waitFor(t, func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, l := range b.lanes {
				if l.acked != l.assigned {
					return false
				}
			}
			return true
		})
	}
	// Bonded mode copies a low-rate flow such as this one on a second path.
	if client.duplicates.Load() != 12 || server.duplicates.Load() != 12 {
		t.Fatal("bonded mode did not send each low-rate packet exactly twice")
	}
	if first.connects.Load() != 1 || second.connects.Load() != 1 {
		t.Fatal("switch reconnected the paths")
	}
	drop()
	for _, b := range []*bond{client, server} {
		waitFor(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.lanes) == 1 })
	}
	exchange(13)
	connect(1)
	waitFor(t, func() bool { active, pending := client.requestMode(false); return !active && !pending })
	exchange(14)
	waitFor(t, func() bool { return client.duplicates.Load() == 13 && server.duplicates.Load() == 13 })
}

func TestCombinedReceipt(t *testing.T) {
	cc, sc := pair(t)
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	client := tls.Client(a, cc)
	client.SetDeadline(time.Now().Add(2 * time.Second))
	l := &lane{conn: tls.Server(z, sc), stats: &health{}, queue: make(chan *packetFrame, 2), receipt: make(chan struct{}, 1)}
	l.received.Store(receiptBytes)
	l.receipt <- struct{}{}
	frame := getFrame(20)
	order.PutUint16(frame.buf[:], dataStriped|20)
	order.PutUint64(frame.buf[2:], 7)
	l.queue <- frame
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := newBond(new(bytes.Buffer), true)
	b.attach(1, [16]byte{1}, l)
	go b.writer(ctx, l, time.Now())
	var buf [recordSize]byte
	n, err := client.Read(buf[:])
	if err != nil || n != 2*header+20 || order.Uint16(buf[:]) != ackFrame || order.Uint64(buf[2:]) != receiptBytes ||
		order.Uint16(buf[header:]) != dataStriped|20 || order.Uint64(buf[header+2:]) != 7 {
		t.Fatalf("expected a receipt and data together, got %d bytes, %v", n, err)
	}
	packet := []byte{0x45, 0, 0, 20, 0, 1, 0, 0, 64, 17, 0, 0, 172, 31, 254, 250, 1, 1, 1, 1}
	if err := deliverOne(b, 1, l, 1, packet, true); err != nil {
		t.Fatal(err)
	}
	n, err = client.Read(buf[:])
	if err != nil || n != header || order.Uint16(buf[:]) != ackFrame || order.Uint64(buf[2:]) != receiptBytes+20 {
		t.Fatalf("missing partial receipt, got %d bytes, %v", n, err)
	}
	if l.stats.tx.Load() != 20 {
		t.Fatal("receipt or header counted as payload")
	}
	waitFor(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.progress == nil
	})
}

func TestRejectUnpairedClient(t *testing.T) {
	client, _ := pair(t)
	// Give the foreign client the correct server trust anchor, but not the paired private key.
	paired, server := pair(t)
	client.RootCAs = paired.RootCAs
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		c := tls.Client(a, client)
		if c.HandshakeContext(ctx) == nil {
			c.Read(make([]byte, 1))
		}
	}()
	if err := tls.Server(b, server).HandshakeContext(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("expected authentication failure, got %v", err)
	}
}

func TestFirstProbeTravelsWithHello(t *testing.T) {
	cc, sc := pair(t)
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	client, _ := makeEnd(t, false)
	stats := &health{}
	go client.runLane(ctx, tls.Client(a, cc), 9, stats, nil)
	server := tls.Server(z, sc)
	server.SetDeadline(time.Now().Add(2 * time.Second))
	var hello [20]byte
	var frame [header + pingSize + 1]byte
	// A server that wanted the heartbeat before answering would deadlock an
	// older client. This client must not need the reply first.
	if _, err := io.ReadFull(server, hello[:]); err != nil || order.Uint32(hello[16:]) != 9 {
		t.Fatal("missing hello", err)
	}
	if _, err := io.ReadFull(server, frame[:]); err != nil || order.Uint16(frame[:]) != pingFrame|(pingSize+1) {
		t.Fatal("the first heartbeat waited for the server's reply", err)
	}
}
