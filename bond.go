package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	tunnel         = "tunbond"
	clientIP       = "172.31.254.250"
	serverIP       = "172.31.254.249"
	mtu            = 1380 // Largest inner packet. The tunnel MTU for peers before 1.15.
	datagramMTU    = 1340 // Tunnel MTU for linkbond/5. Fits one datagram on mobile networks.
	header         = 10   // 4-bit kind, 12-bit payload length, uint64 sequence, timestamp or receipt
	dataStriped    = 0x1000
	pingFrame      = 0x2000
	pongFrame      = 0x3000
	ackFrame       = 0x4000
	pingSize       = 24 // requested mode generation, received bytes, path RTT
	pongSize       = 33 // duplicates, MPTCP flag, skipped copies, active generation, received bytes
	receiptBytes   = 16 << 10
	protocol       = "linkbond/4"
	legacyProtocol = "linkbond/3"
	queueWait      = 250 * time.Millisecond
	copyWait       = 4 * time.Millisecond
	probeFast      = 200 * time.Millisecond // For the first two seconds, to learn the round trip time.
	probeIdle      = time.Second
	recordSize     = 16 << 10
)

var (
	order      = binary.BigEndian
	routerAddr = netip.MustParseAddr(clientIP)
	vpsAddr    = netip.MustParseAddr(serverIP)
	cgnat      = netip.MustParsePrefix("100.64.0.0/10")
)

type window struct {
	high  uint64
	slots [65536]uint64
}

// A later copy may arrive long after the fast path has advanced the window.
func (w *window) accept(seq uint64) bool {
	if seq == 0 || (seq <= w.high && w.high-seq >= uint64(len(w.slots))) {
		return false
	}
	i := seq % uint64(len(w.slots))
	if w.slots[i] == seq {
		return false
	}
	w.slots[i] = seq
	if seq > w.high {
		w.high = seq
	}
	return true
}

type counters struct{ tx, rx atomic.Uint64 }
type health struct {
	counters
	tier            linkTier // Protected by bond.mu, including changes on a live path.
	drops, connects atomic.Uint64
	online, mptcp   atomic.Bool
	rtt, jitter     atomic.Int64
	quality         atomic.Pointer[probeQuality]
	problem         atomic.Value
}

type lane struct {
	conn            *tls.Conn
	sys             syscall.RawConn // Nil when the kernel cannot report on the WAN path.
	kernel          kernelWatch
	recent          copyRing
	legacy          bool
	queue           chan *packetFrame
	stats           *health
	stalled         bool // Only the TUN reader updates this flag.
	assigned, acked uint64
	feedbackAt      time.Time
	probedAt        time.Time
	every, lastGap  time.Duration // Longest and latest of the last two probe intervals.
	top             uint64        // Highest striped sequence received on this path.
	doubtAt         time.Time
	progressAt      time.Time
	resumeAt        time.Time
	repairedAt      time.Time
	penalty         time.Duration
	rate            deliveryRate
	pressed         bool // The sender wanted to give this path more than its credit allowed.
	baseRTT         time.Duration
	baseAt          time.Time
	pending         repairWindow
	shed            codel // Copies only. Only the writer uses it.
	received        atomic.Uint64
	partialReceipts atomic.Bool
	receipt         chan struct{}
	receiptDue      bool
	receipted       uint64        // Bytes the peer confirmed by receipt. Equals acked unless UDP confirmed some.
	udp             *datagramPath // linkbond/5. Nil unless negotiated.
}

type bond struct {
	tun               io.ReadWriter
	server            bool
	epoch             [16]byte
	mu                sync.Mutex
	peer              [16]byte
	lanes             map[uint32]*lane
	learned           map[uint32]learnedPath
	seen              window
	requested, active uint64
	sequence          uint64
	space             chan struct{}
	progress          *time.Timer
	reorder           reorderQueue
	gapWait           atomic.Int64
	front             frontQueue
	sending           sync.Mutex   // Held while a packet moves to the paths, in TUN order.
	target, interval  atomic.Int64 // CoDel settings for the front queue.
	rate              deliveryRate
	counters
	duplicates, remoteDuplicates atomic.Uint64
	datagrams                    *datagramServer // linkbond/5 on the server. Nil without a UDP socket.
	resize                       func(int)       // Sets the server's tunnel MTU for its peer. Nil on a client.
}

func newBond(tun io.ReadWriter, server bool) *bond {
	b := &bond{tun: tun, server: server, lanes: make(map[uint32]*lane), space: make(chan struct{}, 1)}
	rand.Read(b.epoch[:])
	b.gapWait.Store(int64(reorderWait))
	b.front.ready = make(chan struct{}, 1)
	b.target.Store(int64(codelTarget))
	b.interval.Store(int64(codelInterval))
	b.reorder.out.setup(tun)
	return b
}

func (b *bond) attach(id uint32, epoch [16]byte, l *lane) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.peer != epoch {
		for k, other := range b.lanes {
			other.conn.NetConn().Close()
			delete(b.lanes, k)
		}
		b.seen = window{}
		b.reorder.reset()
		b.active = 0
		b.sequence = 0
		b.rate = deliveryRate{}
		clear(b.learned)
		b.duplicates.Store(0)
		b.peer = epoch
		b.remoteDuplicates.Store(0)
	}
	now := time.Now()
	if old := b.lanes[id]; old != nil {
		old.conn.NetConn().Close()
		delete(b.lanes, id)
		b.repair(old, now)
		b.learn(id, old, now)
	}
	// A reconnected path starts from what its last connection measured.
	if known, ok := b.learned[id]; ok && now.Sub(known.at) < 30*time.Second {
		l.rate.perMS, l.baseRTT, l.baseAt = known.perMS, known.baseRTT, now
	}
	delete(b.learned, id)
	b.lanes[id] = l
}

type learnedPath struct {
	perMS   uint64
	baseRTT time.Duration
	at      time.Time
}

func (b *bond) learn(id uint32, l *lane, now time.Time) {
	if l.rate.perMS > 0 {
		if b.learned == nil {
			b.learned = make(map[uint32]learnedPath)
		}
		b.learned[id] = learnedPath{l.rate.perMS, l.baseRTT, now}
	}
}

func (b *bond) detach(id uint32, l *lane) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lanes[id] == l {
		delete(b.lanes, id)
		b.repair(l, time.Now())
		b.learn(id, l, time.Now())
	}
	l.pending.clear()
	b.replay(l, time.Now())
	l.recent.clear()
	for len(l.queue) > 0 {
		(<-l.queue).release()
	}
	l.stats.online.Store(false)
}

func (b *bond) sendPackets() error {
	defer b.reorder.reset()
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.forward()
	}()
	var busy []*lane
	var err error
	for err == nil {
		frame := getFrame(0)
		var n int
		n, err = b.readPacket(frame)
		// An address the peer rejects would leave a hole in its reorder queue.
		if err != nil || n > mtu || !validPacket(frame.buf[header:header+n], !b.server) {
			frame.release()
			continue
		}
		frame.n = n
		b.tx.Add(uint64(n))
		b.front.note(frame, time.Now())
		// With nothing waiting, skip the queue and the wakeup it costs.
		if b.sending.TryLock() {
			direct := b.front.count.Load() == 0 && b.send(frame, false, &busy)
			b.sending.Unlock()
			if direct {
				continue
			}
		}
		// A bulk sender can be waiting for credit while a call needs a
		// single packet. The bond lock still serializes sequence numbers.
		if frame.thin && frame.buf[header+9] != 6 {
			b.mu.Lock()
			sent := b.active&1 != 0 && len(b.lanes) > 0 && b.stripe(frame, false)
			if sent && len(b.lanes) > 1 {
				b.watchProgress()
			}
			b.mu.Unlock()
			if sent {
				continue
			}
		}
		b.front.push(frame)
	}
	b.front.close()
	<-done
	return err
}

// One receipt of data should not look like a standing queue on a slow
// tunnel. Called with b.mu held.
func (b *bond) queueTarget() time.Duration {
	if b.rate.perMS == 0 {
		return codelTarget
	}
	return min(codelCeiling, max(codelTarget, time.Duration(3*receiptBytes/2/b.rate.perMS)*time.Millisecond))
}

// Drain the front queue. Waits for a path here, never in the TUN reader.
func (b *bond) forward() {
	var busy []*lane
	for {
		b.sending.Lock()
		frame := b.front.take(time.Now(), time.Duration(b.target.Load()), time.Duration(b.interval.Load()))
		if frame != nil {
			b.send(frame, true, &busy)
		}
		b.sending.Unlock()
		if frame == nil && !b.front.wait() {
			return
		}
	}
}

// Hand one packet to the paths. Called with b.sending held. Without wait it
// reports false and leaves the packet alone when no path can take it now.
func (b *bond) send(frame *packetFrame, wait bool, busy *[]*lane) bool {
	b.mu.Lock()
	if len(b.lanes) == 0 {
		b.mu.Unlock()
		frame.release()
		return true
	}
	if b.active&1 != 0 {
		sent := b.stripe(frame, wait)
		if sent && len(b.lanes) > 1 {
			b.watchProgress()
		}
		b.mu.Unlock()
		return sent
	}
	b.sequence++
	order.PutUint64(frame.buf[2:], b.sequence)
	order.PutUint16(frame.buf[:], uint16(frame.n))
	sent := false
	now := time.Now()
	through := backup
	if len(b.lanes) > 1 {
		through = b.trafficTier(now)
	}
	var only *lane
	carriers := 0
	skipStalled := b.copyPath(through) // linkbond/5
	carries := func(l *lane) bool {
		// A new v4 server lane has no priority until its first client probe.
		return l.stats.tier <= through && !(b.server && !l.legacy && l.feedbackAt.IsZero()) && !(skipStalled && l.udpStalled())
	}
	for _, l := range b.lanes {
		if carries(l) {
			carriers++
		}
	}
	frame.solo = carriers == 1 // Before a queue shares the frame.
	for _, l := range b.lanes {
		if !carries(l) {
			continue
		}
		frame.retain()
		select {
		case l.queue <- frame:
			sent, only = true, l
			if l.stalled && len(l.queue) <= cap(l.queue)/2 {
				l.stalled = false
			}
		default:
			*busy = append(*busy, l)
		}
	}
	if !sent && !wait {
		for range *busy {
			frame.release()
		}
		clear(*busy)
		*busy = (*busy)[:0]
		b.sequence--
		b.mu.Unlock()
		return false
	}
	// No receipt covers a copy. If its only path stalls, resend it.
	if carriers == 1 && only != nil && len(b.lanes) > 1 {
		only.recent.add(frame.retain(), now)
	}
	b.watchProgress()
	b.mu.Unlock()
	if len(*busy) > 0 {
		sendBusyCopies(*busy, frame, sent)
		clear(*busy)
		*busy = (*busy)[:0]
	}
	frame.release()
	return true
}

// Waiting on every extra copy paces the tunnel to the slowest WAN, even
// when its probes are healthy. Only the first copy needs the full timeout.
func sendBusyCopies(busy []*lane, frame *packetFrame, sent bool) {
	var wait context.Context
	for _, l := range busy {
		if sent && l.stalled {
			frame.release()
			l.stats.drops.Add(1)
			continue
		}
		if wait == nil {
			grace := queueWait
			if sent {
				grace = copyWait
			}
			var cancel context.CancelFunc
			wait, cancel = context.WithTimeout(context.Background(), grace)
			defer cancel()
		}
		l.stalled = true
		select {
		case l.queue <- frame:
			if !sent {
				sent, wait = true, nil
			}
		case <-wait.Done():
			frame.release()
			l.stats.drops.Add(1)
		}
	}
}

func validPacket(packet []byte, server bool) bool {
	if len(packet) < 20 || packet[0]>>4 != 4 || int(order.Uint16(packet[2:4])) != len(packet) {
		return false
	}
	src := netip.AddrFrom4([4]byte(packet[12:16]))
	dst := netip.AddrFrom4([4]byte(packet[16:20]))
	if !server {
		return dst == routerAddr
	}
	return src == routerAddr && (dst == vpsAddr || (dst.IsGlobalUnicast() && !dst.IsPrivate() && !cgnat.Contains(dst)))
}

// Account for a data frame and queue its packet for delivery. A frame that
// arrived over UDP (linkbond/5) is confirmed by ACK frames, not receipts, and
// a resend after random loss says nothing about the other paths.
func (b *bond) receive(id uint32, l *lane, seq uint64, packet []byte, striped bool, in *inbound, tcp bool) error {
	valid := validPacket(packet, b.server)
	if valid {
		l.stats.rx.Add(uint64(len(packet)))
	}
	b.mu.Lock()
	if b.lanes[id] != l {
		b.mu.Unlock()
		return net.ErrClosed
	}
	if striped && tcp {
		if seq > l.top {
			l.top = seq
		} else {
			b.doubtOthers(l)
		}
		total := l.received.Add(uint64(len(packet)))
		if total%receiptBytes < uint64(len(packet)) {
			l.notifyReceipt()
		}
		l.receiptDue = true
		b.watchProgress()
	}
	if !valid {
		b.mu.Unlock()
		return nil
	}
	if !b.seen.accept(seq) {
		b.mu.Unlock()
		b.duplicates.Add(1)
		return nil
	}
	b.mu.Unlock()
	in.add(seq, packet, striped)
	return nil
}

// Write a path's queued packets. A new peer session resets the reorder
// queue only after closing every path, so a path still attached delivers
// into the session that accepted its packets.
func (b *bond) deliver(id uint32, l *lane, in *inbound) error {
	defer in.clear()
	b.mu.Lock()
	if b.lanes[id] != l {
		b.mu.Unlock()
		return net.ErrClosed
	}
	b.reorder.Lock()
	b.mu.Unlock()
	defer b.reorder.Unlock()
	var err error
	for _, p := range in.packets {
		if err = b.output(p.seq, p.packet, p.striped); err != nil {
			break
		}
	}
	return errors.Join(err, b.reorder.out.flush())
}

func (l *lane) notifyReceipt() {
	select {
	case l.receipt <- struct{}{}:
	default:
	}
}

// A copy that waited too long behind a slow path is worth less than the
// delay it adds. Striped packets must arrive, so they always pass.
func (l *lane) keep(frame *packetFrame, now time.Time) bool {
	if order.Uint16(frame.buf[:])&0xf000 != 0 || !l.shed.drop(now, now.Sub(frame.at), copyTarget, codelInterval, len(l.queue) > 0) {
		return true
	}
	frame.release()
	l.stats.drops.Add(1)
	return false
}

func (l *lane) pull(now time.Time) *packetFrame {
	for {
		select {
		case frame := <-l.queue:
			if l.keep(frame, now) {
				return frame
			}
		default:
			return nil
		}
	}
}

func (l *lane) write(frame []byte) error {
	l.conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	_, err := l.conn.Write(frame)
	return err
}

func (b *bond) writer(ctx context.Context, l *lane, started time.Time) error {
	every := probeFast
	tick := time.NewTimer(every)
	defer tick.Stop()
	if b.server || l.udp != nil {
		tick.Stop() // Only the client probes.
	}
	if !b.server && l.udp != nil {
		// A UDP writer can wait on its window or pacing, so heartbeats keep
		// their own schedule. Writes on the TLS connection are serialized.
		go func() {
			for wait := probeFast; ; {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				var err error
				if wait, err = b.heartbeat(l, started, time.Now()); err != nil {
					l.conn.NetConn().Close()
					return
				}
			}
		}()
	}
	var lastReceipt uint64
	var batch [recordSize]byte
	for {
		var frame *packetFrame
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-tick.C:
			var err error
			if every, err = b.heartbeat(l, started, now); err != nil {
				return err
			}
			tick.Reset(every)
			continue
		case <-l.receipt:
		case frame = <-l.queue:
		}
		now := time.Now()
		if frame != nil && !l.keep(frame, now) {
			frame = l.pull(now)
		}
		out := batch[:0]
		total := l.received.Load()
		if total != lastReceipt && (frame == nil || total/receiptBytes != lastReceipt/receiptBytes) {
			out = batch[:header]
			order.PutUint16(out, ackFrame)
			order.PutUint64(out[2:], total)
			lastReceipt = total
		} else if frame == nil {
			continue
		}
		if err := b.writeBatch(l, frame, out, now); err != nil {
			return err
		}
	}
}

// Send a heartbeat and return the interval to the next one. Slow down in
// steps the peer's liveness window can follow.
func (b *bond) heartbeat(l *lane, started, now time.Time) (time.Duration, error) {
	if err := b.probe(l, started); err != nil {
		return 0, err
	}
	if now.Sub(started) > 2*time.Second {
		return min(probeIdle, max(probeFast, 2*l.lastGap)), nil
	}
	return probeFast, nil
}

// The client's heartbeat. It carries the requested mode, the bytes received
// on this path and the path's round trip time.
func (b *bond) probe(l *lane, started time.Time) error {
	var ping [header + pingSize + 1]byte
	b.mu.Lock()
	tier, generation := l.stats.tier, b.requested
	l.probed(time.Now())
	b.watchProgress()
	b.mu.Unlock()
	n := pingSize
	if !l.legacy {
		ping[header+pingSize] = byte(tier)
		n++
	} else if tier != primary {
		return errPriorityServer
	}
	order.PutUint16(ping[:2], pingFrame|uint16(n))
	order.PutUint64(ping[2:], uint64(time.Since(started)))
	order.PutUint64(ping[header:], generation)
	order.PutUint64(ping[header+8:], l.received.Load())
	order.PutUint64(ping[header+16:], uint64(l.stats.rtt.Load()))
	return l.write(ping[:header+n])
}

// Combine a due receipt and queued data without waiting for another frame.
func (b *bond) writeBatch(l *lane, frame *packetFrame, out []byte, now time.Time) error {
	if l.udp.carrying() { // linkbond/5
		return b.writeDatagrams(l, frame, out, now)
	}
	if frame == nil {
		if frame = l.pull(now); frame == nil {
			return l.write(out)
		}
	}
	available := len(l.queue)
	if available == cap(l.queue)-1 {
		b.wakeSender()
	}
	payload := frame.n
	var err error
	if available == 0 && len(out) == 0 {
		err = l.write(frame.bytes())
		frame.release()
	} else {
		out = append(out, frame.bytes()...)
		frame.release()
		for available > 0 && len(out)+header+mtu <= cap(out) {
			next := <-l.queue
			available--
			if !l.keep(next, now) {
				continue
			}
			out = append(out, next.bytes()...)
			payload += next.n
			next.release()
		}
		err = l.write(out)
	}
	if err == nil {
		l.stats.tx.Add(uint64(payload))
	}
	return err
}

func (b *bond) readFrames(id uint32, l *lane, started time.Time) error {
	reader := bufio.NewReaderSize(l.conn, 32768)
	var buf [header + mtu]byte
	var lastRTT, jitter time.Duration
	var quality probeQuality
	var sampled time.Time
	var lastReceipt uint64
	var mptcp bool
	if b.server {
		mptcp, _ = l.conn.NetConn().(*net.TCPConn).MultipathTCP()
	}
	in := new(inbound)
	var alive time.Time // The liveness deadline this loop set last.
	for {
		if len(in.packets) > 0 && !in.more(reader) && (alive.IsZero() || !l.drain(reader, in, alive)) {
			if err := b.deliver(id, l, in); err != nil {
				return err
			}
		}
		if _, err := io.ReadFull(reader, buf[:header]); err != nil {
			return err
		}
		field := order.Uint16(buf[:2])
		kind, n := field&0xf000, int(field&0xfff)
		seq := order.Uint64(buf[2:header])
		if n > mtu {
			return errors.New("frame too large")
		}
		payload := buf[header : header+n]
		data := (kind == 0 || kind == dataStriped) && n >= 20
		if data {
			payload = in.room(n)
		}
		if _, err := io.ReadFull(reader, payload); err != nil {
			return err
		}
		switch {
		case kind == ackFrame && n == 0:
			if seq > lastReceipt && seq/receiptBytes == lastReceipt/receiptBytes {
				l.partialReceipts.Store(true)
			}
			lastReceipt = seq
			if _, err := b.feedback(id, l, 0, seq); err != nil {
				return err
			}
			continue
		case kind == pingFrame && b.server:
			if l.legacy {
				if n != pingSize {
					return errors.New("invalid legacy probe")
				}
			} else {
				if n != pingSize+1 || linkTier(payload[pingSize]) > backup {
					return errors.New("invalid link priority probe")
				}
				b.mu.Lock()
				l.stats.tier = linkTier(payload[pingSize])
				b.mu.Unlock()
			}
			b.mu.Lock()
			l.probed(time.Now())
			b.mu.Unlock()
			gen, err := b.feedback(id, l, order.Uint64(payload), order.Uint64(payload[8:]))
			if err != nil {
				return err
			}
			l.stats.rtt.Store(int64(min(order.Uint64(payload[16:]), uint64(6*time.Second))))
			b.setGapWait()
			order.PutUint16(buf[:2], pongFrame|pongSize)
			order.PutUint64(buf[header:], b.duplicates.Load())
			buf[header+8] = 0
			if mptcp {
				buf[header+8] = 1
			}
			order.PutUint64(buf[header+9:], l.stats.drops.Swap(0))
			order.PutUint64(buf[header+17:], gen)
			order.PutUint64(buf[header+25:], l.received.Load())
			if err := l.write(buf[:header+pongSize]); err != nil {
				return err
			}
		case kind == pongFrame && n == pongSize && !b.server:
			rtt := time.Since(started) - time.Duration(seq)
			if rtt < 0 || rtt > 6*time.Second {
				return errors.New("path probe timed out")
			}
			if _, err := b.feedback(id, l, order.Uint64(payload[17:]), order.Uint64(payload[25:])); err != nil {
				return err
			}
			l.stats.rtt.Store(int64(rtt))
			b.setGapWait()
			// The quality estimate is defined for one sample per second.
			if now := time.Now(); now.Sub(sampled) >= 900*time.Millisecond {
				if lastRTT != 0 {
					jitter = (jitter*3 + (lastRTT - rtt).Abs()) / 4
				}
				lastRTT, sampled = rtt, now
				sample := quality.observe(now, rtt, jitter)
				quality = sample
				l.stats.quality.Store(&sample)
				l.stats.jitter.Store(int64(jitter))
			}
			l.stats.mptcp.Store(payload[8] == 1)
			l.stats.drops.Add(order.Uint64(payload[9:]))
			if !l.stats.online.Swap(true) {
				l.stats.connects.Add(1)
			}
			count := order.Uint64(payload[:8])
			for current := b.remoteDuplicates.Load(); count > current; current = b.remoteDuplicates.Load() {
				if b.remoteDuplicates.CompareAndSwap(current, count) {
					break
				}
			}
		case data:
			if err := b.receive(id, l, seq, payload, kind == dataStriped, in, true); err != nil {
				return err
			}
			continue
		default:
			return errors.New("invalid frame")
		}
		// Only a returning heartbeat proves two-way liveness on an asymmetric path.
		alive = time.Now().Add(6 * time.Second)
		l.conn.SetReadDeadline(alive)
	}
}

func (b *bond) runLane(ctx context.Context, conn *tls.Conn, id uint32, stats *health, dial datagramDialer) error {
	defer conn.NetConn().Close()
	stop := context.AfterFunc(ctx, func() { conn.NetConn().Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(7 * time.Second))
	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}
	negotiated := conn.ConnectionState().NegotiatedProtocol
	legacy := negotiated == legacyProtocol
	policy := transportPolicy(negotiated)
	if policy == "" {
		return errors.New("incompatible protocol")
	}
	if legacy && !b.server {
		b.mu.Lock()
		tier := stats.tier
		b.mu.Unlock()
		if tier != primary {
			return errPriorityServer
		}
	}
	var hello [20]byte
	var peer [16]byte
	l := &lane{conn: conn, legacy: legacy, stats: stats, queue: make(chan *packetFrame, 512), receipt: make(chan struct{}, 1)}
	if sc, ok := conn.NetConn().(syscall.Conn); ok {
		l.sys, _ = sc.SyscallConn()
	}
	started := time.Now()
	if b.server {
		if _, err := io.ReadFull(conn, hello[:]); err != nil {
			return err
		}
		copy(peer[:], hello[:16])
		id = order.Uint32(hello[16:])
		if id == 0 {
			return errors.New("invalid interface")
		}
		if _, err := conn.Write(b.epoch[:]); err != nil {
			return err
		}
	} else {
		copy(hello[:], b.epoch[:])
		order.PutUint32(hello[16:], id)
		if _, err := conn.Write(hello[:]); err != nil {
			return err
		}
		// Every server reads the hello and then its frames, so the first
		// heartbeat need not wait for the reply. That saves a round trip
		// before the path carries traffic.
		if err := b.probe(l, started); err != nil {
			return err
		}
		if _, err := io.ReadFull(conn, peer[:]); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.resize != nil {
		if policy != "tcp" {
			b.resize(datagramMTU)
		} else {
			b.resize(mtu)
		}
	}
	// linkbond/5: data moves to UDP once the path answers there.
	if policy != "tcp" {
		l.udp = b.openDatagrams(conn, hello[:], id, l, dial)
	}
	b.attach(id, peer, l)
	defer b.detach(id, l)
	session, cancel := context.WithCancel(ctx)
	defer cancel()
	if l.udp != nil {
		defer l.udp.close()
		l.udp.start(session)
	}
	done := make(chan error, 1)
	go func() {
		done <- b.writer(session, l, started)
		conn.NetConn().Close()
	}()
	err := b.readFrames(id, l, started)
	cancel()
	conn.NetConn().Close()
	writeErr := <-done
	if writeErr != nil && !errors.Is(writeErr, context.Canceled) {
		return fmt.Errorf("write: %w", writeErr)
	}
	return err
}
