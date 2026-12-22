package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/tls"
	"errors"
	"log"
	"math"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// linkbond/5 keeps the TLS connection of each path for the handshake,
// heartbeats, receipts and fallback, and carries data frames in encrypted
// UDP datagrams once the path answers over UDP. A lost datagram costs one
// resend on the path that delivers first, not a stalled TCP stream.
//
// Datagram: token (8) | packet number (8) | AES-256-GCM of LinkBond frames.
const (
	datagramProtocol  = "linkbond/5"
	speedProtocol     = "linkbond/5-speed"
	latencyProtocol   = "linkbond/5-latency"
	datagramLabel     = "linkbond/5 udp"
	datagramHeader    = 16
	datagramTag       = 16
	datagramRoom      = header + datagramMTU                        // Frames per datagram.
	datagramMax       = datagramHeader + datagramRoom + datagramTag // UDP payload: a 1410-byte IPv4 packet.
	udpAckFrame       = 0x5000                                      // ACK ranges. Only in datagrams.
	udpProbeFrame     = 0x6000                                      // Validation and keepalive. Only in datagrams.
	probeReply        = 1                                           // Probe flags.
	probeAcknowledge  = 2                                           // Acknowledge instead of replying.
	replaySize        = 4096
	ackRanges         = 16
	ackEvery          = 10 // Data datagrams per acknowledgment.
	ackDelay          = 10 * time.Millisecond
	sentRing          = 8192 // Datagrams a path can have in flight.
	validateEvery     = 200 * time.Millisecond
	validateSlow      = 2 * time.Second // After ten unanswered probes.
	keepaliveEvery    = 5 * time.Second
	udpBusyTick       = 10 * time.Millisecond
	datagramBatchSize = 16
	gatherCount       = 24
	gatherLongest     = 3 * time.Millisecond
	// A key seals at most 2^23 datagrams (RFC 9001, section 6.6). Packet
	// number pn uses key generation pn >> keyBits, so both ends change keys
	// at the same datagram without a message.
	keyBits = 23
)

var errNoPeer = errors.New("no UDP address for the peer yet")

// The server prefers a requested queue policy. A 1.15 peer understands
// plain linkbond/5 and uses its existing mode-dependent policy instead.
func protocols() []string {
	return transportProtocols("auto")
}

func transportProtocols(policy string) []string {
	if os.Getenv("LINKBOND_UDP") == "0" || policy == "tcp" {
		return []string{protocol, legacyProtocol}
	}
	base := []string{datagramProtocol, protocol, legacyProtocol}
	switch policy {
	case "server":
		return append([]string{speedProtocol, latencyProtocol}, base...)
	case "speed":
		return append([]string{speedProtocol}, base...)
	case "latency":
		return append([]string{latencyProtocol}, base...)
	}
	return base
}

func transportPolicy(negotiated string) string {
	switch negotiated {
	case speedProtocol:
		return "speed"
	case latencyProtocol:
		return "latency"
	case datagramProtocol:
		return "auto"
	case protocol, legacyProtocol:
		return "tcp"
	}
	return ""
}

// Opens a client's UDP socket for one path, bound like its TCP connection.
type datagramDialer func() (*net.UDPConn, error)

type datagramPeer struct {
	addr  netip.AddrPort
	local netip.Addr // The address the client sent to, used as the reply source.
	oob   []byte
}

// Received packet numbers in a sliding window (RFC 6479). The window also
// supplies the ranges for acknowledgments.
type replayWindow struct {
	high  uint64
	words [replaySize / 64]uint64
}

func (w *replayWindow) has(pn uint64) bool {
	return w.words[pn/64%uint64(len(w.words))]>>(pn%64)&1 != 0
}

// The lowest packet number the window still answers for.
func (w *replayWindow) low() uint64 {
	if w.high <= replaySize-64 {
		return 1
	}
	return w.high - (replaySize - 64) + 1
}

func (w *replayWindow) fresh(pn uint64) bool {
	if pn == 0 {
		return false
	}
	if pn > w.high {
		return true
	}
	return pn >= w.low() && !w.has(pn)
}

// Call only after the datagram authenticates.
func (w *replayWindow) mark(pn uint64) {
	if pn > w.high {
		words := uint64(len(w.words))
		for i, n := w.high/64+1, uint64(0); i <= pn/64 && n < words; i, n = i+1, n+1 {
			w.words[i%words] = 0
		}
		w.high = pn
	}
	w.words[pn/64%uint64(len(w.words))] |= 1 << (pn % 64)
}

type ackRange struct{ low, high uint64 }

// Up to cap(out) ranges of received numbers, newest first.
func (w *replayWindow) ranges(out []ackRange) []ackRange {
	if w.high == 0 {
		return out
	}
	low, pn := w.low(), w.high
	full := func(pn uint64) uint64 { return w.words[pn/64%uint64(len(w.words))] }
	for len(out) < cap(out) {
		for pn >= low && !w.has(pn) {
			if pn%64 == 63 && full(pn) == 0 && pn-63 >= low {
				pn -= 64
			} else {
				pn--
			}
		}
		if pn < low {
			break
		}
		high := pn
		for pn >= low && w.has(pn) {
			if pn%64 == 63 && full(pn) == math.MaxUint64 && pn-63 >= low {
				pn -= 64
			} else {
				pn--
			}
		}
		out = append(out, ackRange{pn + 1, high})
	}
	return out
}

// ACK frame: kind and length, largest received (8), then the delay since the
// newest data datagram arrived in microseconds (4), how far that datagram is
// below the largest (2), when it arrived in microseconds of the receiver's
// clock (4), the number of ranges (1), the length of the first range (2) and,
// for each further range, the missing numbers before it (2) and its length (2).
func appendAck(out []byte, ranges []ackRange, newest uint64, delay time.Duration, arrived uint32) []byte {
	out = order.AppendUint16(out, udpAckFrame|uint16(9+4*len(ranges)))
	out = order.AppendUint64(out, ranges[0].high)
	out = order.AppendUint32(out, uint32(min(delay/time.Microsecond, math.MaxUint32)))
	out = order.AppendUint16(out, uint16(min(ranges[0].high-newest, math.MaxUint16)))
	out = order.AppendUint32(out, arrived)
	out = append(out, byte(len(ranges)))
	out = order.AppendUint16(out, uint16(ranges[0].high-ranges[0].low))
	for i, r := range ranges[1:] {
		out = order.AppendUint16(out, uint16(ranges[i].low-r.high-1))
		out = order.AppendUint16(out, uint16(r.high-r.low))
	}
	return out
}

type ackRecord struct {
	ranges  [ackRanges]ackRange
	count   int
	newest  uint64 // The data datagram the delay refers to.
	delay   time.Duration
	arrived uint32
}

func parseAck(largest uint64, payload []byte) (a ackRecord, ok bool) {
	if len(payload) < 13 {
		return a, false
	}
	a.delay = time.Duration(order.Uint32(payload)) * time.Microsecond
	back := uint64(order.Uint16(payload[4:]))
	a.arrived = order.Uint32(payload[6:])
	a.count = int(payload[10])
	if a.count == 0 || a.count > ackRanges || len(payload) != 9+4*a.count || back >= largest {
		return a, false
	}
	a.newest = largest - back
	length := uint64(order.Uint16(payload[11:]))
	if length >= largest {
		return a, false
	}
	a.ranges[0] = ackRange{largest - length, largest}
	for i := 1; i < a.count; i++ {
		gap, length := uint64(order.Uint16(payload[9+4*i:])), uint64(order.Uint16(payload[11+4*i:]))
		prev := a.ranges[i-1].low
		if gap == 0 || prev <= gap+1+length {
			return a, false
		}
		high := prev - gap - 1
		a.ranges[i] = ackRange{high - length, high}
	}
	return a, true
}

type sentPacket struct {
	pn      uint64
	order   uint64 // Count of data datagrams sent before this one.
	size    int
	striped uint64         // Inner bytes of striped frames, confirmed on the lane when acknowledged.
	frames  []*packetFrame // Striped frames to resend if the datagram is lost.
	mark    deliveryMark
	live    bool
	probed  bool
}

// The UDP flow of one path. Created for one TLS connection.
type datagramPath struct {
	b        *bond
	l        *lane
	id       uint32
	token    uint64
	state    tls.ConnectionState // For the keys of later generations.
	hello    []byte
	seals    keyRing
	opens    keyRing
	conn     *net.UDPConn    // Client: connected to the server.
	shared   *datagramServer // Server: the listener's socket.
	peer     atomic.Pointer[datagramPeer]
	started  time.Time
	pn       atomic.Uint64
	on       atomic.Bool  // Outbound data goes over UDP.
	sentAt   atomic.Int64 // Last datagram sent, in Unix nanoseconds.
	pacing   atomic.Uint64
	window   atomic.Uint64 // Credit without the scheduler's lead, in bytes.
	perMS    atomic.Uint64 // Delivery rate for the scheduler.
	wake     chan struct{}
	in       inbound         // Data frames of the current receive batch.
	sleeping atomic.Bool     // The timer waits longer than a busy tick.
	ctx      context.Context // Ends with the lane's session.
	cancel   context.CancelFunc
	group    sync.WaitGroup

	rx struct {
		sync.Mutex
		replay   replayWindow
		newest   uint64 // Newest data datagram received.
		newestAt time.Time
		unacked  int
		firstAt  time.Time
	}
	tx struct {
		sync.Mutex
		ring       []sentPacket
		lowest     uint64 // Below this nothing is outstanding.
		largest    uint64 // Largest packet number acknowledged.
		acked      uint64 // Highest send order acknowledged.
		sends      uint64
		count      int
		lastSent   time.Time
		progressAt time.Time
		cc         congestion
		pto        int
		probedAt   time.Time // Last probe timeout.
		askedAt    time.Time // Last check before a fallback.
		probeAt    time.Time
		probes     int
		retryAt    time.Time
		fallbacks  int
		validAt    time.Time
		closed     bool
		dropped    uint64 // Striped bytes of lost datagrams not yet confirmed on the lane.
		losses     uint64
		lossAt     time.Time // Start of the current loss window, with the counts at that time.
		lossSends  uint64
		lossLosses uint64
		lossyTo    time.Time // The path counts as lossy, or as failing, until then.
		failingTo  time.Time
	}
	// Writer only.
	tokens   float64
	tokensAt time.Time
	frames   []*packetFrame
	out      *datagramBatch
	batched  int
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Both ends export the same 72 bytes from the TLS connection for each key
// generation: a key for each direction and, from generation 0, the token
// that names the flow on the server's shared socket.
func deriveDatagramKeys(state *tls.ConnectionState, hello []byte, gen uint64, server bool) (seal, open cipher.AEAD, token uint64, err error) {
	material, err := state.ExportKeyingMaterial(datagramLabel, order.AppendUint64(slices.Clip(hello), gen), 72)
	if err != nil {
		return nil, nil, 0, err
	}
	up, down := material[:32], material[32:64]
	if server {
		up, down = down, up
	}
	if seal, err = newGCM(up); err == nil {
		open, err = newGCM(down)
	}
	return seal, open, order.Uint64(material[64:]), err
}

type datagramKey struct {
	gen  uint64
	aead cipher.AEAD
}

// The keys of the current and the previous generation, so a datagram
// reordered across a change still opens.
type keyRing struct {
	mu    sync.Mutex
	slots [2]atomic.Pointer[datagramKey]
}

// Returns nil if the generation's key cannot be derived.
func (r *keyRing) get(gen uint64, derive func(uint64) (cipher.AEAD, error)) cipher.AEAD {
	if k := r.slots[gen%2].Load(); k != nil && k.gen == gen {
		return k.aead
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if k := r.slots[gen%2].Load(); k != nil && k.gen == gen {
		return k.aead
	}
	aead, err := derive(gen)
	if err != nil {
		return nil
	}
	r.slots[gen%2].Store(&datagramKey{gen, aead})
	return aead
}

func (p *datagramPath) sealKey(gen uint64) (cipher.AEAD, error) {
	seal, _, _, err := deriveDatagramKeys(&p.state, p.hello, gen, p.shared != nil)
	return seal, err
}

func (p *datagramPath) openKey(gen uint64) (cipher.AEAD, error) {
	_, open, _, err := deriveDatagramKeys(&p.state, p.hello, gen, p.shared != nil)
	return open, err
}

// Returns nil when the path cannot use UDP, which leaves data on TCP.
func (b *bond) openDatagrams(conn *tls.Conn, hello []byte, id uint32, l *lane, dial datagramDialer) *datagramPath {
	if (b.server && b.datagrams == nil) || (!b.server && dial == nil) {
		return nil
	}
	state := conn.ConnectionState()
	seal, open, token, err := deriveDatagramKeys(&state, hello, 0, b.server)
	if err != nil {
		return nil
	}
	p := &datagramPath{b: b, l: l, id: id, token: token, state: state, hello: slices.Clone(hello), started: time.Now(), wake: make(chan struct{}, 1)}
	p.seals.slots[0].Store(&datagramKey{0, seal})
	p.opens.slots[0].Store(&datagramKey{0, open})
	p.tx.ring = make([]sentPacket, sentRing)
	p.tx.lowest = 1
	if b.server {
		p.shared = b.datagrams // Before add: the client's first datagram may already be waiting.
		if !b.datagrams.add(p) {
			return nil
		}
		return p
	}
	if p.conn, err = dial(); err != nil {
		log.Printf("UDP for path %d: %v", id, err)
		return nil
	}
	return p
}

func (p *datagramPath) start(ctx context.Context) {
	p.ctx, p.cancel = context.WithCancel(ctx)
	ctx = p.ctx
	if p.conn != nil {
		p.out = newDatagramBatch(p.conn, datagramBatchSize, datagramMax)
	} else {
		p.out = newDatagramBatch(p.shared.conn, datagramBatchSize, datagramMax)
	}
	p.group.Add(1)
	go func() {
		defer p.group.Done()
		p.run(ctx)
	}()
	if p.conn != nil {
		p.group.Add(1)
		go func() {
			defer p.group.Done()
			receiveDatagrams(newDatagramBatch(p.conn, 4*datagramBatchSize, 2048), func(buf []byte, _ datagramPeer, now time.Time) (*datagramPath, bool) {
				if order.Uint64(buf) != p.token {
					return nil, false
				}
				return p, p.receive(buf, datagramPeer{}, now)
			})
		}()
	}
}

// Read datagrams in batches. Deliver each path's data and acknowledge it once
// per batch. While datagrams arrive more often than every 250 µs, wait a
// millisecond between reads, so one wakeup and one system call cover several.
// Wait up to three for about gatherCount full datagrams, so more segments of
// each connection reach the TUN device as one packet. Acknowledgments do not
// wait that long: a sender answers a batch of them with a burst.
func receiveDatagrams(batch *datagramBatch, handle func([]byte, datagramPeer, time.Time) (*datagramPath, bool)) {
	var due, touched []*datagramPath
	var last time.Time
	var gather time.Duration
	for {
		if gather > 0 {
			time.Sleep(gather)
		}
		n, err := batch.read()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		now := time.Now()
		size := 0
		for i := range n {
			size += batch.sizes[i]
			if batch.sizes[i] < datagramHeader+datagramTag {
				continue
			}
			p, ack := handle(batch.bufs[i][:batch.sizes[i]], batch.peers[i], now)
			if p != nil && !slices.Contains(touched, p) {
				touched = append(touched, p)
			}
			if ack && !slices.Contains(due, p) {
				due = append(due, p)
			}
		}
		for _, p := range touched {
			p.deliver()
		}
		for _, p := range due {
			p.acknowledge(now)
		}
		clear(due)
		clear(touched)
		due, touched = due[:0], touched[:0]
		// A full batch means more is waiting; read again at once.
		each := now.Sub(last) / time.Duration(n)
		if gather = 0; n < len(batch.bufs) && (n > 1 || each < 250*time.Microsecond) {
			gather = time.Millisecond
			if size > n*datagramMax/2 {
				gather = max(gather, min(gatherLongest, gatherCount*each))
			}
		}
		last = now
	}
}

func (p *datagramPath) close() {
	if p.shared != nil {
		p.shared.remove(p)
	}
	if p.conn != nil {
		p.conn.Close()
	}
	if p.cancel != nil {
		p.cancel()
	}
	p.group.Wait()
	p.on.Store(false)
	p.tx.Lock()
	defer p.tx.Unlock()
	p.tx.closed = true
	for i := range p.tx.ring {
		p.forget(&p.tx.ring[i])
	}
}

// Reports whether the lane's session has ended.
func (p *datagramPath) ended() bool { return p.ctx != nil && p.ctx.Err() != nil }

// Nil-safe so callers need not check for linkbond/5.
func (p *datagramPath) carrying() bool { return p != nil && p.on.Load() }

func (p *datagramPath) credit(lead time.Duration) uint64 {
	return p.window.Load() + p.perMS.Load()*uint64(lead/time.Millisecond)
}

func (p *datagramPath) write(buf []byte) error {
	if p.shared != nil {
		peer := p.peer.Load()
		if peer == nil {
			return errNoPeer
		}
		return writeDatagram(p.shared.conn, buf, peer)
	}
	_, err := p.conn.Write(buf)
	return err
}

// A timestamp that wraps after 71 minutes. Differences stay exact.
func micros(d time.Duration) uint32 { return uint32(d / time.Microsecond) }

func datagramNonce(pn uint64) (nonce [12]byte) {
	order.PutUint64(nonce[4:], pn)
	return nonce
}

// Seal the frames in buf[datagramHeader:n] under packet number pn and send them.
func (p *datagramPath) transmit(buf []byte, n int, pn uint64, now time.Time) error {
	size := p.sealDatagram(buf, n, pn)
	if size == 0 {
		return nil
	}
	p.sentAt.Store(now.UnixNano())
	return p.write(buf[:size])
}

// Wake the timer if it sleeps longer than a busy tick.
func (p *datagramPath) poke() {
	if !p.sleeping.Load() {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Reports whether the path owes an acknowledgment now.
func (p *datagramPath) receive(buf []byte, from datagramPeer, now time.Time) bool {
	pn := order.Uint64(buf[8:])
	p.rx.Lock()
	// A packet number more than one key generation ahead cannot be genuine.
	fresh := p.rx.replay.fresh(pn) && pn>>keyBits <= p.rx.replay.high>>keyBits+1
	p.rx.Unlock()
	if !fresh {
		return false
	}
	open := p.opens.get(pn>>keyBits, p.openKey)
	if open == nil {
		return false
	}
	nonce := datagramNonce(pn)
	plain, err := open.Open(buf[datagramHeader:datagramHeader], nonce[:], buf[datagramHeader:], buf[:datagramHeader])
	if err != nil {
		return false
	}
	p.rx.Lock()
	newest := pn > p.rx.replay.high
	reordered := !newest || pn != p.rx.replay.high+1
	p.rx.replay.mark(pn)
	p.rx.Unlock()
	// Like WireGuard, follow the client to a new NAT mapping, but only for
	// an authenticated datagram newer than any before.
	if p.shared != nil && newest && from.addr.IsValid() {
		if old := p.peer.Load(); old == nil || old.addr != from.addr || old.local != from.local {
			from.oob = replyControl(from.local)
			p.peer.Store(&from)
			if old == nil {
				p.poke()
			}
		}
	}
	data := false
	for len(plain) >= header {
		field := order.Uint16(plain)
		kind, n := field&0xf000, int(field&0xfff)
		seq := order.Uint64(plain[2:])
		if header+n > len(plain) {
			break
		}
		payload := plain[header : header+n]
		plain = plain[header+n:]
		switch {
		case (kind == 0 || kind == dataStriped) && n >= 20:
			data = true
			if p.in.used+n > len(p.in.arena) {
				p.deliver()
			}
			room := p.in.room(n)
			copy(room, payload)
			p.b.receive(p.id, p.l, seq, room, kind == dataStriped, &p.in, false)
		case kind == udpAckFrame:
			p.onAck(seq, payload, now)
		case kind == udpProbeFrame && n >= 1 && payload[0]&probeAcknowledge != 0:
			data, reordered = true, true
		case kind == udpProbeFrame && n >= 1:
			p.onProbe(seq, payload, now)
		}
	}
	if !data {
		return false
	}
	p.rx.Lock()
	p.rx.newest, p.rx.newestAt = max(p.rx.newest, pn), now
	first := p.rx.unacked == 0
	if first {
		p.rx.firstAt = now
	}
	p.rx.unacked++
	due := p.rx.unacked >= ackEvery || reordered
	p.rx.Unlock()
	if first && !due {
		p.poke() // The timer sends the acknowledgment within ackDelay.
	}
	return due
}

// Write the data frames this path received in one batch, so the TUN writer
// can combine their segments.
func (p *datagramPath) deliver() {
	if len(p.in.packets) > 0 {
		p.b.deliver(p.id, p.l, &p.in)
	}
}

func (p *datagramPath) acknowledge(now time.Time) {
	var list [ackRanges]ackRange
	p.rx.Lock()
	if p.rx.unacked == 0 {
		p.rx.Unlock()
		return
	}
	ranges := p.rx.replay.ranges(list[:0])
	newest, delay, arrived := p.rx.newest, now.Sub(p.rx.newestAt), micros(p.rx.newestAt.Sub(p.started))
	p.rx.unacked = 0
	p.rx.Unlock()
	if len(ranges) == 0 || newest > ranges[0].high || ranges[0].high-newest > math.MaxUint16 {
		return
	}
	var buf [datagramMax]byte
	out := appendAck(buf[:datagramHeader], ranges, newest, delay, arrived)
	p.transmit(buf[:], len(out), p.pn.Add(1), now)
}

// Padded probes check that full-size datagrams pass in both directions
// before data moves to UDP. A keepalive is small.
func (p *datagramPath) probe(stamp uint64, reply bool, size int, now time.Time) {
	var buf [datagramMax]byte
	size = min(max(size, 1), datagramRoom-header)
	order.PutUint16(buf[datagramHeader:], udpProbeFrame|uint16(size))
	order.PutUint64(buf[datagramHeader+2:], stamp)
	if reply {
		buf[datagramHeader+header] = probeReply
	}
	p.transmit(buf[:], datagramHeader+header+size, p.pn.Add(1), now)
}

func (p *datagramPath) onProbe(stamp uint64, payload []byte, now time.Time) {
	if payload[0]&probeReply == 0 {
		p.probe(stamp, true, len(payload), now)
		return
	}
	rtt := now.Sub(p.started) - time.Duration(stamp)
	if rtt <= 0 || rtt > 6*time.Second || len(payload) < datagramRoom-header {
		return
	}
	p.b.mu.Lock()
	measured := float64(p.l.rate.perMS) * 1000
	p.b.mu.Unlock()
	p.tx.Lock()
	validated := !p.on.Load() && !p.tx.closed && !now.Before(p.tx.retryAt)
	if validated {
		p.tx.cc.reset(rtt, float64(p.perMS.Load())*1000, measured/2)
		p.tx.validAt, p.tx.probes = now, 0
		p.publish()
		p.on.Store(true)
	}
	p.tx.Unlock()
	if validated {
		// The peer acknowledges promptly, so a small backlog need not wait a second to count as stuck.
		p.l.partialReceipts.Store(true)
		p.b.wakeSender()
	}
}

// Rates and credit for the writer and the scheduler. Called with tx held.
func (p *datagramPath) publish() {
	c := &p.tx.cc
	p.pacing.Store(uint64(c.pacing()))
	p.window.Store(c.credit(0))
	p.perMS.Store(uint64(c.bw / 1000))
}

func (p *datagramPath) onAck(largest uint64, payload []byte, now time.Time) {
	a, ok := parseAck(largest, payload)
	if !ok {
		return
	}
	var settled uint64
	var lost []*packetFrame
	p.tx.Lock()
	if p.tx.closed {
		p.tx.Unlock()
		return
	}
	c := &p.tx.cc
	sent := p.pn.Load()
	for _, r := range a.ranges[:a.count] {
		for pn := max(r.low, p.tx.lowest); pn <= min(r.high, sent); pn++ {
			rec := &p.tx.ring[pn%sentRing]
			if !rec.live || rec.pn != pn {
				continue
			}
			if pn == a.newest {
				c.observe(now, now.Sub(rec.mark.at), a.delay)
				c.oneWay(now, int32(a.arrived-micros(rec.mark.at.Sub(p.started))))
			}
			c.ack(&rec.mark, rec.size, now)
			settled += rec.striped
			p.tx.acked = max(p.tx.acked, rec.order)
			p.forget(rec)
			p.tx.progressAt, p.tx.pto = now, 0
			c.recovered(now)
		}
	}
	p.tx.largest = max(p.tx.largest, min(largest, sent))
	lost = p.detectLoss(now, lost)
	c.update(now)
	p.publish()
	dropped := p.tx.dropped
	p.tx.dropped = 0
	p.tx.Unlock()
	p.b.settleDatagrams(p, settled, dropped, lost, now)
}

// Release a record's frames. Called with tx held.
func (p *datagramPath) forget(rec *sentPacket) {
	for _, f := range rec.frames {
		f.release()
	}
	clear(rec.frames)
	rec.frames = rec.frames[:0]
	if rec.live {
		rec.live = false
		p.tx.count--
	}
}

// RACK (RFC 9002, section 6.1): a datagram is lost once three later data
// datagrams were acknowledged, or once it is 9/8 of a round trip older than
// an acknowledged one. Returns the striped frames to resend. Called with tx held.
func (p *datagramPath) detectLoss(now time.Time, lost []*packetFrame) []*packetFrame {
	c := &p.tx.cc
	wait := max(c.rtt.srtt, c.rtt.latest)*9/8 + 2*time.Millisecond
	for pn := p.tx.lowest; pn < p.tx.largest; pn++ {
		rec := &p.tx.ring[pn%sentRing]
		if !rec.live || rec.pn != pn {
			if pn == p.tx.lowest {
				p.tx.lowest++
			}
			continue
		}
		if p.tx.acked < rec.order+3 && now.Sub(rec.mark.at) < wait {
			continue
		}
		lost = p.drop(rec, lost, false)
		if pn == p.tx.lowest {
			p.tx.lowest++
		}
	}
	return lost
}

// Count a record as lost and hand its striped frames to the caller, unless
// a probe timeout already resent them and again is false. The lane counts
// the bytes as confirmed, since the resend is a new assignment. Called with
// tx held.
func (p *datagramPath) drop(rec *sentPacket, lost []*packetFrame, again bool) []*packetFrame {
	p.tx.cc.lose(rec.size, rec.mark.at)
	p.tx.losses++
	p.tx.dropped += rec.striped
	if !rec.probed || again {
		lost = append(lost, rec.frames...)
		clear(rec.frames)
		rec.frames = rec.frames[:0]
	}
	p.forget(rec)
	return lost
}

// Record a data datagram before it leaves. Returns false when the path has
// fallen back to TCP, leaving the frames with the caller. Otherwise the
// record takes the references of striped frames and releases the others.
func (p *datagramPath) record(n int, frames []*packetFrame, now time.Time) (uint64, []*packetFrame, bool) {
	var lost []*packetFrame
	p.tx.Lock()
	defer p.tx.Unlock()
	if !p.on.Load() || p.tx.closed {
		return 0, nil, false
	}
	pn := p.pn.Add(1)
	rec := &p.tx.ring[pn%sentRing]
	if rec.live {
		// Unanswered for a full ring: count it lost.
		lost = p.drop(rec, lost, false)
	}
	if p.tx.count == 0 {
		p.tx.progressAt = now
		p.poke()
	}
	p.tx.sends++
	rec.pn, rec.order, rec.size, rec.striped, rec.live, rec.probed = pn, p.tx.sends, n+datagramTag+28, 0, true, false
	for _, f := range frames {
		switch {
		case order.Uint16(f.buf[:])&0xf000 == dataStriped:
			rec.frames = append(rec.frames, f)
			rec.striped += uint64(f.n)
		case f.solo:
			rec.frames = append(rec.frames, f)
		default:
			f.release()
		}
	}
	p.tx.cc.sent(&rec.mark, rec.size, now)
	p.tx.count++
	p.tx.lastSent = now
	return pn, lost, true
}

// The probe timeout (RFC 9002, section 6.2.1), at least one and a half
// round trips, doubling while probes go unanswered. Called with tx held.
func (p *datagramPath) timeout() time.Duration {
	c := &p.tx.cc
	// The receiver's ACK delay plus one tick of its timer.
	return (c.rtt.srtt + max(4*c.rtt.rttvar, c.rtt.srtt/2) + 2*ackDelay) << min(p.tx.pto, 6)
}

// A busy path already has several acknowledgments due. On a quiet path
// wait for an unanswered probe so a lost last datagram is not a stall.
func (p *datagramPath) stall(now time.Time) (bool, time.Duration) {
	p.tx.Lock()
	defer p.tx.Unlock()
	return p.stallLocked(now)
}

func (p *datagramPath) stallLocked(now time.Time) (bool, time.Duration) {
	c := &p.tx.cc
	silence := now.Sub(p.tx.progressAt)
	busy := p.tx.count >= 3*ackEvery && silence > max(60*time.Millisecond, c.rtt.srtt+max(2*c.rtt.rttvar, 2*ackDelay))
	unanswered := p.tx.pto > 0 && now.Sub(p.tx.probedAt) > c.rtt.srtt+ackDelay+20*time.Millisecond &&
		silence > max(60*time.Millisecond, 2*c.smoothed()+20*time.Millisecond+ackDelay)
	if p.tx.count == 0 || (!busy && !unanswered) {
		return false, 0
	}
	c.stalled(now)
	return true, p.tx.lastSent.Add(p.timeout()).Sub(now)
}

// Loss over the last quarter second, held for two seconds so a path does not
// flap between states. Lossy means more than one datagram in fifty, as
// kernelWatch judges TCP retransmissions, and lets Secondary help. Failing
// means more than one in ten: the path still answers, but it no longer works
// well enough to keep the next priority out. Also reports whether any
// datagram is unacknowledged.
func (p *datagramPath) health(now time.Time) (lossy, failing, outstanding bool) {
	const hold = 2 * time.Second
	p.tx.Lock()
	defer p.tx.Unlock()
	if now.Sub(p.tx.lossAt) >= 250*time.Millisecond {
		lost, sent := p.tx.losses-p.tx.lossLosses, p.tx.sends-p.tx.lossSends
		if lost >= 2 && lost*50 > sent {
			p.tx.lossyTo = now.Add(hold)
		}
		if lost >= 3 && lost*10 > sent {
			p.tx.failingTo = now.Add(hold)
		}
		p.tx.lossAt, p.tx.lossSends, p.tx.lossLosses = now, p.tx.sends, p.tx.losses
	}
	return now.Before(p.tx.lossyTo), now.Before(p.tx.failingTo), p.tx.count > 0
}

// A stalled UDP path would only lose a copy. Called with b.mu held.
func (l *lane) udpStalled() bool { return l.udp.carrying() && l.kernel.stalled }

// Reports whether a path that may carry copies is not a stalled UDP path.
// Called with b.mu held.
func (b *bond) copyPath(through linkTier) bool {
	for _, l := range b.lanes {
		if l.stats.tier <= through && !l.udpStalled() {
			return true
		}
	}
	return false
}

// Hold the writer while the path is stalled or its window is full. Called
// by the writer.
func (p *datagramPath) wait() {
	for p.carrying() && !p.ended() {
		p.tx.Lock()
		stalled, wait := p.stallLocked(time.Now())
		if stalled {
			p.tx.Unlock()
			if wait <= 0 {
				return // One datagram per probe timeout, even with a full window.
			}
			p.flush()
			time.Sleep(min(wait, udpBusyTick))
			continue
		}
		// The ring must hold every datagram in flight.
		full := float64(p.tx.cc.inflight) >= p.tx.cc.window() || p.tx.count >= sentRing-datagramBatchSize
		p.tx.Unlock()
		if !full {
			return
		}
		p.flush()
		time.Sleep(time.Millisecond)
	}
}

// The writer found no more data. Packets still waiting for credit are not a
// lack of data. Called by the writer.
func (p *datagramPath) idle() {
	if p.b.front.count.Load() > 0 {
		return
	}
	p.tx.Lock()
	p.tx.cc.idle()
	p.tx.Unlock()
}

// Wait until the pacing rate allows size more bytes, sending the batch
// first. Called by the writer.
func (p *datagramPath) pace(size int) {
	for !p.ended() {
		now := time.Now()
		rate := max(float64(p.pacing.Load()), 1e4)
		burst := max(4*datagramMax, rate*0.002)
		p.tokens = min(burst, p.tokens+rate*now.Sub(p.tokensAt).Seconds())
		p.tokensAt = now
		if p.tokens >= float64(size) {
			p.tokens -= float64(size)
			return
		}
		p.flush()
		time.Sleep(time.Duration((float64(size) - p.tokens) / rate * 1e9))
	}
}

// Send the datagrams the writer has sealed. Called by the writer.
func (p *datagramPath) flush() {
	if p.batched == 0 {
		return
	}
	var peer *datagramPeer
	if p.shared != nil {
		if peer = p.peer.Load(); peer == nil {
			p.batched = 0
			return
		}
	}
	p.out.write(p.batched, peer)
	p.sentAt.Store(time.Now().UnixNano())
	p.batched = 0
}

// Seal buf[datagramHeader:n] in place under packet number pn. Returns the datagram's length.
func (p *datagramPath) sealDatagram(buf []byte, n int, pn uint64) int {
	order.PutUint64(buf, p.token)
	order.PutUint64(buf[8:], pn)
	nonce := datagramNonce(pn)
	seal := p.seals.get(pn>>keyBits, p.sealKey)
	if seal == nil {
		return 0
	}
	return len(seal.Seal(buf[:datagramHeader], nonce[:], buf[datagramHeader:n], buf[:datagramHeader]))
}

// Send queued frames in datagrams. Called by the lane's writer when UDP
// carries its data; out holds a receipt for data that arrived over TCP.
func (b *bond) writeDatagrams(l *lane, frame *packetFrame, out []byte, now time.Time) error {
	p := l.udp
	if len(out) > 0 {
		if err := l.write(out); err != nil {
			if frame != nil {
				frame.release()
			}
			return err
		}
	}
	defer p.flush()
	for budget := 64; ; budget-- {
		if p.ended() {
			if frame != nil {
				frame.release()
			}
			return context.Canceled
		}
		if frame == nil && budget > 0 {
			frame = l.pull(now)
		}
		if frame == nil {
			if budget > 0 {
				p.idle()
			}
			return nil
		}
		if header+frame.n > datagramRoom {
			// Read before the tunnel MTU changed for this peer.
			err := l.write(frame.bytes())
			frame.release()
			if err != nil {
				return err
			}
			frame = nil
			continue
		}
		p.wait()
		buf := p.out.bufs[p.batched]
		n, payload := datagramHeader, 0
		frames := p.frames[:0]
		for frame != nil && n+header+frame.n <= datagramHeader+datagramRoom {
			n += copy(buf[n:], frame.bytes())
			frames = append(frames, frame)
			payload += frame.n
			frame = nil
			if budget > 1 && datagramHeader+datagramRoom-n >= header+20 {
				if frame = l.pull(now); len(l.queue) >= cap(l.queue)-1 {
					b.wakeSender()
				}
			}
		}
		p.frames = frames
		slot := p.batched
		p.pace(n + datagramTag + 28)
		if p.batched != slot {
			// The wait sent the batch, so this datagram moves to the first slot.
			buf = p.out.bufs[p.batched]
			copy(buf, p.out.bufs[slot][:n])
		}
		now = time.Now()
		pn, lost, ok := p.record(n, frames, now)
		if !ok {
			// UDP fell back while this datagram waited.
			p.flush()
			for _, f := range frames {
				err := l.write(f.bytes())
				f.release()
				if err != nil {
					if frame != nil {
						frame.release()
					}
					return err
				}
			}
		} else {
			p.out.sizes[p.batched] = p.sealDatagram(buf, n, pn)
			if p.batched++; p.batched == len(p.out.bufs) {
				p.flush()
			}
			if lost != nil {
				p.tx.Lock()
				dropped := p.tx.dropped
				p.tx.dropped = 0
				p.tx.Unlock()
				b.settleDatagrams(p, 0, dropped, lost, now)
			}
		}
		clear(p.frames)
		l.stats.tx.Add(uint64(payload))
	}
}

// Confirm delivered and lost bytes on the lane, then resend the striped
// frames of lost datagrams. Takes the references in lost.
func (b *bond) settleDatagrams(p *datagramPath, delivered, dropped uint64, lost []*packetFrame, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := p.l
	if b.lanes[p.id] == l {
		if delivered+dropped > 0 {
			l.acked = min(l.assigned, l.acked+delivered+dropped)
			l.pending.confirm(l.acked)
			b.wakeSender()
		}
		if delivered > 0 {
			b.rate.observe(now, delivered, true)
			b.target.Store(int64(b.queueTarget()))
			l.progressAt = now
		}
		if !p.carrying() {
			// After a fallback, the TCP connection starts its own progress check.
			l.progressAt = now
		} else if rate := p.perMS.Load(); rate > 0 {
			l.rate.perMS = rate
		}
	}
	b.resend(lost, now)
}

// Resend each frame on the path that would deliver it first. A resend
// replaces bytes the path just confirmed, so it need not wait for credit.
// Called with b.mu held. Takes the references in frames.
func (b *bond) resend(frames []*packetFrame, now time.Time) {
	for _, f := range frames {
		if order.Uint16(f.buf[:])&0xf000 != dataStriped {
			b.resendCopy(f, now)
			continue
		}
		l := b.choosePath(now)
		if l == nil {
			through := b.trafficTier(now)
			for _, c := range b.lanes {
				if c.stats.tier <= through && c.available(now) && len(c.queue) < cap(c.queue) &&
					(l == nil || c.delay() < l.delay()) {
					l = c
				}
			}
		}
		// Only senders holding b.mu fill a queue, so the room checked here stays.
		if l == nil || len(l.queue) == cap(l.queue) {
			f.release()
			continue
		}
		// The queue owns the frame once it is in, so account for it first.
		l.account(f, now)
		if len(b.lanes) > 1 {
			l.pending.remember(l.assigned, f.retain())
		}
		l.queue <- f
	}
}

// A lost copy that no other path carried goes out once more on every path
// the priorities now allow. No receipt covers copies, so none is accounted
// for, and one older than a second is no longer worth sending. Called with
// b.mu held. Takes the reference.
func (b *bond) resendCopy(f *packetFrame, now time.Time) {
	defer f.release()
	if now.Sub(f.at) > time.Second {
		return
	}
	through := b.trafficTier(now)
	for _, l := range b.lanes {
		if l.stats.tier <= through && l.available(now) && len(l.queue) < cap(l.queue) {
			l.queue <- f.retain()
		}
	}
}

// Timers for one path: delayed acknowledgments, loss detection, probe
// timeouts, fallback to TCP and validation probes.
func (p *datagramPath) run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-p.wake:
		}
		// A poke during the tick waits in the channel, so the next select sees it.
		p.sleeping.Store(true)
		next := p.tick(time.Now())
		if next <= udpBusyTick {
			p.sleeping.Store(false)
		}
		timer.Reset(next)
	}
}

func (p *datagramPath) tick(now time.Time) time.Duration {
	p.b.mu.Lock()
	heartbeat := p.l.feedbackAt // Only the TCP connection updates it.
	bonded := p.b.active&1 != 0
	p.b.mu.Unlock()
	p.rx.Lock()
	unacked := p.rx.unacked > 0
	due := unacked && now.Sub(p.rx.firstAt) >= ackDelay
	p.rx.Unlock()
	if due {
		p.acknowledge(now)
	}
	var lost []*packetFrame
	probe, keepalive, elicit := false, false, false
	p.tx.Lock()
	if p.tx.closed {
		p.tx.Unlock()
		return time.Hour
	}
	c := &p.tx.cc
	c.deep = p.state.NegotiatedProtocol == speedProtocol || (bonded && p.state.NegotiatedProtocol != latencyProtocol)
	c.lowLatency = p.state.NegotiatedProtocol == latencyProtocol
	if p.tx.count > 0 {
		lost = p.detectLoss(now, lost)
		silent := now.Sub(p.tx.progressAt)
		if p.on.Load() && silent > max(time.Second, 4*c.rtt.srtt) && heartbeat.After(p.tx.progressAt) {
			// After an outage the TCP connection can recover first. Ask again
			// over UDP now that the link works, and leave only without an answer.
			if !p.tx.askedAt.After(p.tx.progressAt) {
				p.tx.askedAt, elicit = now, true
			} else if now.Sub(p.tx.askedAt) > max(250*time.Millisecond, 3*c.rtt.srtt) {
				lost = p.fallback(now, lost)
			}
		} else if pto := p.timeout(); silent > pto && now.Sub(p.tx.probedAt) > pto {
			// Like TCP's retransmission timer, count from the oldest datagram
			// still unacknowledged: a steady stream to a dead path, such as
			// pings in Redundant mode, would otherwise keep restarting it.
			lost = p.probeTimeout(lost)
			p.tx.probedAt, elicit = now, true
		}
		p.publish()
	}
	if p.on.Load() {
		if now.Sub(p.tx.validAt) > 30*time.Second {
			p.tx.fallbacks = 0
		}
		keepalive = p.shared == nil && now.UnixNano()-p.sentAt.Load() > int64(keepaliveEvery)
	} else if !now.Before(p.tx.probeAt) && !now.Before(p.tx.retryAt) && (p.shared == nil || p.peer.Load() != nil) {
		probe = true
		p.tx.probes++
		p.tx.probeAt = now.Add(validateEvery)
		if p.tx.probes > 10 {
			p.tx.probeAt = now.Add(validateSlow)
		}
	}
	busy := p.tx.count > 0
	dropped := p.tx.dropped
	p.tx.dropped = 0
	wait := time.Second
	if !p.on.Load() && (p.shared == nil || p.peer.Load() != nil) {
		wait = min(wait, max(time.Millisecond, p.tx.probeAt.Sub(now), p.tx.retryAt.Sub(now)))
	}
	p.tx.Unlock()
	if lost != nil || dropped > 0 {
		p.b.settleDatagrams(p, 0, dropped, lost, now)
	}
	stamp := uint64(now.Sub(p.started))
	if elicit {
		p.elicit(now)
	}
	if probe {
		p.probe(stamp, false, datagramRoom-header, now)
	} else if keepalive {
		p.probe(stamp, false, 1, now)
	}
	if busy || unacked {
		return udpBusyTick
	}
	return wait
}

// Nothing came back over UDP for a second while the TCP connection still
// delivered a heartbeat: move data to TCP and resend what UDP still owed.
// When both are silent the link is down, and UDP finds its return sooner
// than a TCP connection in retransmission backoff. Validation resumes after
// 1, 2, 4 ... 32 seconds, so a path that passes probes but loses data does
// not flap. Called with tx held.
func (p *datagramPath) fallback(now time.Time, lost []*packetFrame) []*packetFrame {
	p.on.Store(false)
	for i := range p.tx.ring {
		if rec := &p.tx.ring[i]; rec.live {
			lost = p.drop(rec, lost, true)
		}
	}
	p.tx.cc.inflight = 0
	p.tx.lowest = p.pn.Load() + 1
	p.tx.fallbacks++
	p.tx.retryAt = now.Add(time.Second << min(p.tx.fallbacks-1, 5))
	p.tx.probeAt, p.tx.probes = time.Time{}, 0
	log.Printf("UDP on path %d went silent; data returns to TCP", p.id)
	return lost
}

// After a probe timeout, ask the peer to acknowledge a small datagram on
// this path. Its acknowledgment shows the older datagrams lost, so a path
// that comes back after an outage carries data again without waiting for
// the writer (RFC 9002, section 6.2.4).
func (p *datagramPath) elicit(now time.Time) {
	var buf [datagramMax]byte
	n := datagramHeader + header + 1
	order.PutUint16(buf[datagramHeader:], udpProbeFrame|1)
	buf[datagramHeader+header] = probeAcknowledge
	pn, lost, ok := p.record(n, nil, now)
	if !ok {
		return
	}
	p.transmit(buf[:], n, pn, now)
	if lost != nil {
		p.tx.Lock()
		dropped := p.tx.dropped
		p.tx.dropped = 0
		p.tx.Unlock()
		p.b.settleDatagrams(p, 0, dropped, lost, now)
	}
}

// Resend the newest unacknowledged striped frames once, in case the tail of
// a burst was lost and no later datagram can reveal it. Called with tx held.
func (p *datagramPath) probeTimeout(lost []*packetFrame) []*packetFrame {
	p.tx.pto++
	sent := p.pn.Load()
	for pn := sent; pn >= p.tx.lowest && pn > 0 && sent-pn < sentRing; pn-- {
		rec := &p.tx.ring[pn%sentRing]
		if !rec.live || rec.pn != pn || len(rec.frames) == 0 {
			continue
		}
		if rec.probed {
			break
		}
		rec.probed = true
		for _, f := range rec.frames {
			lost = append(lost, f.retain())
		}
		break
	}
	return lost
}

// The server's UDP socket, shared by all paths on the TLS listener's port.
type datagramServer struct {
	conn  *net.UDPConn
	mu    sync.RWMutex
	paths map[uint64]*datagramPath
}

func newDatagramServer(conn *net.UDPConn) *datagramServer {
	return &datagramServer{conn: conn, paths: make(map[uint64]*datagramPath)}
}

func (s *datagramServer) add(p *datagramPath) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paths[p.token] != nil {
		return false
	}
	s.paths[p.token] = p
	return true
}

func (s *datagramServer) remove(p *datagramPath) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paths[p.token] == p {
		delete(s.paths, p.token)
	}
}

func (s *datagramServer) run() {
	receiveDatagrams(newDatagramBatch(s.conn, 4*datagramBatchSize, 2048), func(buf []byte, from datagramPeer, now time.Time) (*datagramPath, bool) {
		s.mu.RLock()
		p := s.paths[order.Uint64(buf)]
		s.mu.RUnlock()
		if p == nil {
			return nil, false
		}
		return p, p.receive(buf, from, now)
	})
}
