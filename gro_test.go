package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

type vectorTun struct {
	writes chan []byte
	reject bool
}

func (v *vectorTun) writeVector(parts [][]byte) error {
	if v.reject && parts[0][1] != gsoNone {
		return syscall.EINVAL
	}
	v.writes <- bytes.Join(parts, nil)
	return nil
}

func (v *vectorTun) taken() [][]byte {
	var all [][]byte
	for len(v.writes) > 0 {
		all = append(all, <-v.writes)
	}
	return all
}

func refSum(b []byte) uint16 {
	var s uint32
	for i := 0; i < len(b); i += 2 {
		word := uint32(b[i]) << 8
		if i+1 < len(b) {
			word |= uint32(b[i+1])
		}
		s += word
	}
	for s > 0xffff {
		s = s>>16 + s&0xffff
	}
	return uint16(s)
}

func pseudoHeader(p []byte, ihl int) []byte {
	n := len(p) - ihl
	return append(bytes.Clone(p[12:20]), 0, p[9], byte(n>>8), byte(n))
}

// Set the IPv4 and TCP checksums.
func seal(p []byte) []byte {
	ihl := int(p[0]&15) * 4
	p[10], p[11] = 0, 0
	order.PutUint16(p[10:], ^refSum(p[:ihl]))
	if p[9] == 6 {
		p[ihl+16], p[ihl+17] = 0, 0
		order.PutUint16(p[ihl+16:], ^refSum(append(pseudoHeader(p, ihl), p[ihl:]...)))
	}
	return p
}

// A segment from 1.1.1.1:443 to the client with a timestamp option.
func tcpSegment(seq uint32, id uint16, payload int, flags byte) []byte {
	p := make([]byte, 52+payload)
	copy(p, []byte{0x45, 0, 0, 0, byte(id >> 8), byte(id), 0x40, 0, 64, 6, 0, 0, 1, 1, 1, 1, 172, 31, 254, 250, 1, 187, 0xc3, 0x50})
	order.PutUint16(p[2:], uint16(len(p)))
	order.PutUint32(p[24:], seq)
	order.PutUint32(p[28:], 7777)
	p[32], p[33] = 8<<4, flags
	order.PutUint16(p[34:], 502)
	copy(p[40:], []byte{1, 1, 8, 10, 0, 0, 0, 9, 0, 0, 0, 3})
	for i := range payload {
		p[52+i] = byte(seq) + byte(i)
	}
	return seal(p)
}

func flow(first, count, payload int) [][]byte {
	var all [][]byte
	for i := range count {
		all = append(all, tcpSegment(uint32(1000+(first+i)*payload), uint16(40+first+i), payload, 0x10))
	}
	return all
}

// Split written packets as the kernel's software segmentation does.
func resegment(t *testing.T, writes [][]byte) [][]byte {
	t.Helper()
	var out [][]byte
	host := binary.NativeEndian
	for _, write := range writes {
		vnet, p := write[:vnetHeader], write[vnetHeader:]
		if bytes.Equal(vnet, noOffload[:]) {
			out = append(out, p)
			continue
		}
		end, size := 20+int(p[32]>>4)*4, int(host.Uint16(vnet[4:]))
		if vnet[0] != vnetNeedsCsum || vnet[1] != gsoTCPv4 || int(host.Uint16(vnet[2:])) != end ||
			host.Uint16(vnet[6:]) != 20 || host.Uint16(vnet[8:]) != 16 || size == 0 || len(p)-end <= size {
			t.Fatalf("invalid virtio-net header %v for %d bytes", vnet, len(p))
		}
		if int(order.Uint16(p[2:])) != len(p) || refSum(p[:20]) != 0xffff {
			t.Fatal("combined packet has a wrong IPv4 length or header checksum")
		}
		if order.Uint16(p[36:]) != refSum(pseudoHeader(p, 20)) {
			t.Fatal("TCP checksum field does not hold the pseudo-header sum")
		}
		for off := end; off < len(p); off += size {
			s := append(bytes.Clone(p[:end]), p[off:min(off+size, len(p))]...)
			order.PutUint16(s[2:], uint16(len(s)))
			order.PutUint16(s[4:], order.Uint16(p[4:])+uint16((off-end)/size))
			order.PutUint32(s[24:], order.Uint32(p[24:])+uint32(off-end))
			if off+size < len(p) {
				s[33] &^= 0x09
			}
			out = append(out, seal(s))
		}
	}
	return out
}

func expectPackets(t *testing.T, got [][]byte, want ...[]byte) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d packets, want %d", len(got), len(want))
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Fatalf("packet %d differs:\n got %x\nwant %x", i, got[i][:min(60, len(got[i]))], want[i][:min(60, len(want[i]))])
		}
	}
}

func TestChecksum(t *testing.T) {
	for n := range 300 {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rand.Uint32())
		}
		if fold(checksum(b, 0)) != refSum(b) && n > 0 {
			t.Fatalf("checksum of %d bytes", n)
		}
	}
	p := tcpSegment(1, 1, 1328, 0x18)
	if !tcpChecksumValid(p) {
		t.Fatal("valid segment rejected")
	}
	p[100]++
	if tcpChecksumValid(p) {
		t.Fatal("damaged segment accepted")
	}
}

func TestCombinedSegments(t *testing.T) {
	dev := &vectorTun{writes: make(chan []byte, 64)}
	w := &tunWriter{dev: dev, merge: true}
	segments := append(flow(0, 4, 1328), tcpSegment(1000+4*1328, 44, 500, 0x18))
	for _, p := range segments {
		if err := w.add(p, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(dev.writes) != 0 {
		t.Fatal("wrote before the burst ended")
	}
	if err := w.flush(); err != nil {
		t.Fatal(err)
	}
	writes := dev.taken()
	if len(writes) != 1 {
		t.Fatalf("expected one combined write, got %d", len(writes))
	}
	expectPackets(t, resegment(t, writes), segments...)

	// 49 full segments fill an IPv4 packet.
	long := flow(0, 50, 1328)
	for _, p := range long {
		w.add(p, nil)
	}
	w.flush()
	writes = dev.taken()
	if len(writes) != 2 || len(writes[0]) != vnetHeader+52+49*1328 {
		t.Fatalf("expected a 64 KiB packet and one more, got %d writes", len(writes))
	}
	expectPackets(t, resegment(t, writes), long...)
}

func TestSegmentsThatStayApart(t *testing.T) {
	change := func(p []byte, edit func([]byte)) []byte {
		p = bytes.Clone(p)
		edit(p)
		return seal(p)
	}
	damaged := func(p []byte) []byte {
		p = bytes.Clone(p)
		p[60]++
		return p
	}
	full := flow(0, 3, 1328)
	short := tcpSegment(1000+1328, 41, 500, 0x10)
	options := func(p []byte) []byte {
		q := append(append(bytes.Clone(p[:20]), 1, 1, 1, 0), p[20:]...)
		q[0], q[3] = 0x46, byte(len(q))
		return seal(q)
	}
	for _, c := range []struct {
		name    string
		packets [][]byte
		writes  int
	}{
		{"another connection", [][]byte{full[0], change(full[1], func(p []byte) { p[21]++ })}, 2},
		{"a gap", [][]byte{full[0], full[2]}, 2},
		{"a repeat", [][]byte{full[0], full[0]}, 2},
		{"a larger segment after a smaller one", [][]byte{tcpSegment(1000, 40, 500, 0x10), tcpSegment(1500, 41, 1328, 0x10)}, 2},
		{"anything after a short segment", [][]byte{full[0], short, tcpSegment(1000+1328+500, 42, 500, 0x10)}, 2},
		{"anything after PSH", [][]byte{change(full[0], func(p []byte) { p[33] = 0x18 }), full[1]}, 2},
		{"FIN", [][]byte{full[0], change(full[1], func(p []byte) { p[33] = 0x11 })}, 2},
		{"SYN", [][]byte{change(full[0], func(p []byte) { p[33] = 0x12 }), full[1]}, 2},
		{"RST", [][]byte{full[0], change(full[1], func(p []byte) { p[33] = 0x14 })}, 2},
		{"URG", [][]byte{full[0], change(full[1], func(p []byte) { p[33] = 0x30 })}, 2},
		{"CWR", [][]byte{full[0], change(full[1], func(p []byte) { p[33] = 0x90 })}, 2},
		{"IPv4 options", [][]byte{options(full[0]), options(full[1])}, 2},
		{"fragments", [][]byte{change(full[0], func(p []byte) { p[6] = 0x20 }), change(full[1], func(p []byte) { p[6] = 0x20 })}, 2},
		{"another TTL", [][]byte{full[0], change(full[1], func(p []byte) { p[8]-- })}, 2},
		{"another ECN mark", [][]byte{full[0], change(full[1], func(p []byte) { p[1] = 3 })}, 2},
		{"another DF bit", [][]byte{full[0], change(full[1], func(p []byte) { p[6] = 0 })}, 2},
		{"another timestamp", [][]byte{full[0], change(full[1], func(p []byte) { p[47]++ })}, 2},
		{"another acknowledgment", [][]byte{full[0], change(full[1], func(p []byte) { p[31]++ })}, 2},
		{"another window", [][]byte{full[0], change(full[1], func(p []byte) { p[35]++ })}, 2},
		{"a damaged first segment", [][]byte{damaged(full[0]), full[1], full[2]}, 2},
		{"a damaged second segment", [][]byte{full[0], damaged(full[1]), full[2]}, 3},
		{"UDP", [][]byte{change(full[0], func(p []byte) { p[9] = 17 }), change(full[1], func(p []byte) { p[9] = 17 })}, 2},
		{"acknowledgments", [][]byte{tcpSegment(1, 40, 0, 0x10), tcpSegment(1, 41, 0, 0x10)}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			dev := &vectorTun{writes: make(chan []byte, 8)}
			w := &tunWriter{dev: dev, merge: true}
			for _, p := range c.packets {
				if err := w.add(bytes.Clone(p), nil); err != nil {
					t.Fatal(err)
				}
			}
			w.flush()
			writes := dev.taken()
			if len(writes) != c.writes {
				t.Fatalf("got %d writes, want %d", len(writes), c.writes)
			}
			expectPackets(t, resegment(t, writes), c.packets...)
		})
	}
}

func TestRejectedCombinedWrite(t *testing.T) {
	dev := &vectorTun{writes: make(chan []byte, 8), reject: true}
	w := &tunWriter{dev: dev, merge: true}
	segments := flow(0, 4, 1328)
	w.add(segments[0], nil)
	w.add(segments[1], nil)
	if err := w.flush(); err != nil || w.merge {
		t.Fatalf("expected one-by-one writes from now on, got %v", err)
	}
	w.add(segments[2], nil)
	w.add(segments[3], nil)
	w.flush()
	writes := dev.taken()
	if len(writes) != 4 {
		t.Fatalf("got %d writes, want 4", len(writes))
	}
	expectPackets(t, resegment(t, writes), segments...)
}

type readTun struct{ packet []byte }

func (r readTun) Read(buf []byte) (int, error) { return copy(buf, r.packet), nil }
func (r readTun) Write([]byte) (int, error)    { return 0, io.ErrClosedPipe }

func TestReadOffloads(t *testing.T) {
	packet := tcpSegment(1, 1, 300, 0x18)
	partial := bytes.Clone(packet)
	order.PutUint16(partial[36:], refSum(pseudoHeader(partial, 20)))
	host := binary.NativeEndian
	needsCsum := make([]byte, vnetHeader)
	needsCsum[0] = vnetNeedsCsum
	host.PutUint16(needsCsum[6:], 20)
	host.PutUint16(needsCsum[8:], 16)
	gso := make([]byte, vnetHeader)
	gso[1] = gsoTCPv4
	for _, c := range []struct {
		name  string
		read  []byte
		valid bool
	}{
		{"plain", append(noOffload[:], packet...), true},
		{"checksum left to the reader", append(needsCsum, partial...), true},
		{"segmentation left to the reader", append(gso, packet...), false},
		{"short", noOffload[:4], false},
	} {
		b := newBond(readTun{c.read}, false)
		b.reorder.out.dev = &vectorTun{}
		frame := getFrame(0)
		n, err := b.readPacket(frame)
		if err != nil || (n > 0) != c.valid || c.valid && !bytes.Equal(frame.buf[header:header+n], packet) {
			t.Fatalf("%s: read %d bytes, %v", c.name, n, err)
		}
		frame.release()
	}
}

func TestBurstEnds(t *testing.T) {
	frame := func(kind uint16, n int) []byte {
		f := make([]byte, header+n)
		order.PutUint16(f, kind|uint16(n))
		return f
	}
	frames := [][]byte{frame(dataStriped, 40), frame(0, 40), frame(pingFrame, pingSize+1), frame(dataStriped, 40)[:30]}
	reader := bufio.NewReader(bytes.NewReader(bytes.Join(frames, nil)))
	reader.Peek(1)
	in := new(inbound)
	in.used = len(in.arena) - 39
	if in.more(reader) {
		t.Fatal("a full batch must end the burst")
	}
	in.used = 0
	for i, want := range []bool{true, true, false, false} {
		if in.more(reader) != want {
			t.Fatalf("frame %d: more = %v", i, !want)
		}
		reader.Discard(len(frames[i]))
	}
}

// Segments from one burst, from held frames and from the gap timer.
func TestBurstFlush(t *testing.T) {
	dev := &vectorTun{writes: make(chan []byte, 16)}
	b := newBond(nil, false)
	b.reorder.out.dev, b.reorder.out.merge = dev, true
	l := &lane{stats: &health{}}
	b.attach(1, [16]byte{1}, l)
	s := flow(0, 6, 1328)
	burst := func(seqs ...int) [][]byte {
		t.Helper()
		in := new(inbound)
		for _, seq := range seqs {
			if err := b.receive(1, l, uint64(seq), bytes.Clone(s[seq-1]), true, in, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.deliver(1, l, in); err != nil {
			t.Fatal(err)
		}
		return dev.taken()
	}
	writes := burst(1, 2)
	if len(writes) != 1 {
		t.Fatalf("expected one combined write, got %d", len(writes))
	}
	expectPackets(t, resegment(t, writes), s[0], s[1])
	if writes = burst(4); len(writes) != 0 {
		t.Fatal("wrote a segment behind a gap")
	}
	writes = burst(3)
	if len(writes) != 1 {
		t.Fatalf("expected the held segment in the same write, got %d writes", len(writes))
	}
	expectPackets(t, resegment(t, writes), s[2], s[3])
	burst(6)
	select {
	case write := <-dev.writes:
		expectPackets(t, resegment(t, [][]byte{write}), s[5])
	case <-time.After(time.Second):
		t.Fatal("the gap timer did not write the held segment")
	}
}

func TestInterleavedConnections(t *testing.T) {
	dev := &vectorTun{writes: make(chan []byte, 8)}
	w := &tunWriter{dev: dev, merge: true}
	a := flow(0, 3, 1328)
	other := func(p []byte) []byte {
		p = bytes.Clone(p)
		p[21]++
		return seal(p)
	}
	b1, b2 := other(a[0]), other(a[1])
	fin := tcpSegment(1000+3*1328, 43, 0, 0x11)
	udp := bytes.Clone(a[0])
	udp[9] = 17
	seal(udp)
	for _, p := range [][]byte{a[0], b1, a[1], udp, b2, a[2], fin} {
		if err := w.add(p, nil); err != nil {
			t.Fatal(err)
		}
	}
	w.flush()
	writes := dev.taken()
	if len(writes) != 4 {
		t.Fatalf("got %d writes, want 4", len(writes))
	}
	// Another protocol needs no wait. A FIN follows the waiting segments
	// between the same two hosts.
	expectPackets(t, resegment(t, writes), udp, a[0], a[1], a[2], b1, b2, fin)
}

// The burst takes records that crypto/tls already holds, keeps a partial
// record for the next read and restores the liveness deadline.
func TestDrainBufferedRecords(t *testing.T) {
	cc, sc := pair(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	raw, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	accepted, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	held := &holdConn{Conn: raw}
	client, server := tls.Client(held, cc), tls.Server(accepted, sc)
	go client.Handshake()
	if err := server.Handshake(); err != nil {
		t.Fatal(err)
	}
	frame := func(i byte) []byte {
		f := make([]byte, header+40)
		order.PutUint16(f, dataStriped|40)
		f[header+39] = i
		return f
	}
	for i := range byte(2) {
		if _, err := client.Write(frame(i)); err != nil {
			t.Fatal(err)
		}
	}
	held.hold = true
	client.Write(frame(2))
	record := held.out.Bytes()
	raw.Write(record[:20])
	time.Sleep(50 * time.Millisecond)

	l := &lane{conn: server}
	reader := bufio.NewReaderSize(server, 32768)
	in := new(inbound)
	next := func(i byte) {
		t.Helper()
		got := make([]byte, header+40)
		if _, err := io.ReadFull(reader, got); err != nil || !bytes.Equal(got, frame(i)) {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	next(0)
	alive := time.Now().Add(300 * time.Millisecond)
	if in.more(reader) || !l.drain(reader, in, alive) {
		t.Fatal("the record tls already held did not join the burst")
	}
	next(1)
	if l.drain(reader, in, alive) {
		t.Fatal("a partial record joined the burst")
	}
	raw.Write(record[20:])
	next(2)
	start := time.Now()
	if _, err := reader.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) < 150*time.Millisecond {
		t.Fatalf("liveness deadline not restored: %v after %v", err, time.Since(start))
	}
}

type holdConn struct {
	net.Conn
	hold bool
	out  bytes.Buffer
}

func (c *holdConn) Write(b []byte) (int, error) {
	if c.hold {
		return c.out.Write(b)
	}
	return c.Conn.Write(b)
}
