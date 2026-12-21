package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"math/bits"
	"syscall"
	"time"
)

// With IFF_VNET_HDR every packet on the TUN device starts with a struct
// virtio_net_hdr (include/uapi/linux/virtio_net.h) in host byte order.
const (
	vnetHeader    = 10
	vnetNeedsCsum = 1
	gsoNone       = 0
	gsoTCPv4      = 1
	groMax        = 65535 // Largest IPv4 packet.
)

var noOffload [vnetHeader]byte

// Writes one packet made of parts, after the virtio-net header in parts[0].
type vectorWriter interface {
	writeVector(parts [][]byte) error
}

// Connections whose segments one burst can combine at the same time.
const groFlows = 8

// Segments of one TCP connection waiting to be combined, in order.
type tunRun struct {
	parts   [][]byte
	end     int    // IPv4 and TCP header length.
	size    int    // Payload of the first segment.
	length  int    // IPv4 length of the combined packet.
	next    uint32 // TCP sequence the next segment must start at.
	ended   bool   // The last segment was short or pushed.
	checked bool   // The first segment's checksum is valid.
}

// Segments of one TCP connection that arrive in order reach the kernel as one
// packet, which it splits again only where an interface needs it, as GRO does
// for a network card. Each connection keeps its order. Packets of different
// connections in one burst can pass each other. The reorder lock covers the
// writer, and every holder flushes before releasing it, so no packet waits
// past the burst it arrived in.
type tunWriter struct {
	plain  io.Writer
	dev    vectorWriter // Set when packets carry a virtio-net header.
	merge  bool         // The kernel accepts GSO writes.
	runs   [groFlows]tunRun
	active int // Runs in use, oldest first.
	owners []*packetFrame
	vec    [][]byte
	head   [vnetHeader + 80]byte
}

// Queue a packet in arrival order. The packet's memory must stay valid until
// flush, or belong to owner, which the writer holds until then.
func (w *tunWriter) add(packet []byte, owner *packetFrame) error {
	end := 0
	if w.merge {
		end = mergeable(packet)
	}
	if end == 0 {
		// Other TCP packets between the same hosts follow their waiting segments.
		for i := 0; i < w.active; {
			if packet[9] == 6 && bytes.Equal(packet[12:20], w.runs[i].parts[0][12:20]) {
				if err := w.writeRun(i); err != nil {
					return err
				}
				continue
			}
			i++
		}
		return w.write(packet)
	}
	i := w.find(packet)
	if i < w.active {
		if r := &w.runs[i]; r.end == end && r.follows(packet) && r.valid(packet) {
			r.keep(packet, end)
			w.own(owner)
			return nil
		}
		if err := w.writeRun(i); err != nil {
			return err
		}
	} else if w.active == groFlows {
		if err := w.writeRun(0); err != nil {
			return err
		}
	}
	w.runs[w.active].keep(packet, end)
	w.active++
	w.own(owner)
	return nil
}

func (w *tunWriter) own(owner *packetFrame) {
	if owner != nil {
		w.owners = append(w.owners, owner.retain())
	}
}

// The run of p's connection, or active when there is none.
func (w *tunWriter) find(p []byte) int {
	for i := range w.active {
		if bytes.Equal(p[12:24], w.runs[i].parts[0][12:24]) {
			return i
		}
	}
	return w.active
}

// The header length of a TCP segment that can be part of a combined packet,
// or 0. IPv4 options, fragments and flags other than ACK and PSH never merge.
func mergeable(p []byte) int {
	if len(p) < 41 || p[0] != 0x45 || p[9] != 6 || p[6]&0x3f != 0 || p[7] != 0 || int(order.Uint16(p[2:])) != len(p) {
		return 0
	}
	end := 20 + int(p[32]>>4)*4
	if end < 40 || end >= len(p) || p[33]&^0x08 != 0x10 {
		return 0
	}
	return end
}

// Reports whether p, with the run's header length, continues the run without
// a gap and with the same headers apart from length, ID, sequence, checksums
// and a final PSH.
func (r *tunRun) follows(p []byte) bool {
	h := r.parts[0]
	payload := len(p) - r.end
	return !r.ended && payload <= r.size && r.length+payload <= groMax &&
		order.Uint32(p[24:]) == r.next &&
		bytes.Equal(p[:2], h[:2]) && bytes.Equal(p[6:10], h[6:10]) && bytes.Equal(p[12:24], h[12:24]) &&
		bytes.Equal(p[28:33], h[28:33]) && bytes.Equal(p[34:36], h[34:36]) && bytes.Equal(p[38:r.end], h[38:r.end])
}

// A combined packet gets a new checksum, which would hide a damaged segment
// that the receiver would otherwise drop.
func (r *tunRun) valid(p []byte) bool {
	if !r.checked {
		if !tcpChecksumValid(r.parts[0]) {
			return false
		}
		r.checked = true
	}
	return tcpChecksumValid(p)
}

func (r *tunRun) keep(p []byte, end int) {
	payload := len(p) - end
	if len(r.parts) == 0 {
		r.end, r.size, r.length, r.checked = end, payload, len(p), false
		r.next = order.Uint32(p[24:])
	} else {
		r.length += payload
	}
	r.next += uint32(payload)
	r.ended = p[33]&0x08 != 0 || payload < r.size
	r.parts = append(r.parts, p)
}

// Write every waiting run. Called before the reorder lock is released.
func (w *tunWriter) flush() error {
	var err error
	for w.active > 0 {
		if runErr := w.writeRun(0); err == nil {
			err = runErr
		}
	}
	for _, frame := range w.owners {
		frame.release()
	}
	clear(w.owners)
	w.owners = w.owners[:0]
	return err
}

// Write run i and remove it, keeping its storage for reuse.
func (w *tunWriter) writeRun(i int) error {
	r := w.runs[i]
	var err error
	if len(r.parts) > 1 && w.merge {
		if err = w.combine(&r); errors.Is(err, syscall.EINVAL) {
			log.Print("TUN rejected a combined TCP packet, writing packets one at a time: ", err)
			w.merge, err = false, nil
		}
	}
	if len(r.parts) == 1 || !w.merge {
		for _, p := range r.parts {
			if err = w.write(p); err != nil {
				break
			}
		}
	}
	copy(w.runs[i:], w.runs[i+1:w.active])
	w.active--
	clear(r.parts)
	r.parts = r.parts[:0]
	w.runs[w.active] = r
	return err
}

func (w *tunWriter) write(packet []byte) error {
	if w.dev == nil {
		_, err := w.plain.Write(packet)
		return err
	}
	w.vec = append(w.vec[:0], noOffload[:], packet)
	return w.dev.writeVector(w.vec)
}

// The segments stay unchanged, so a kernel that rejects the combined packet
// can still get each of them.
func (w *tunWriter) combine(r *tunRun) error {
	first := r.parts[0]
	out := w.head[:vnetHeader+r.end]
	ip := out[vnetHeader:]
	copy(ip, first[:r.end])
	host := binary.NativeEndian
	out[0], out[1] = vnetNeedsCsum, gsoTCPv4
	host.PutUint16(out[2:], uint16(r.end))
	host.PutUint16(out[4:], uint16(r.size))
	host.PutUint16(out[6:], 20)
	host.PutUint16(out[8:], 16)
	order.PutUint16(ip[2:], uint16(r.length))
	ip[10], ip[11] = 0, 0
	order.PutUint16(ip[10:], ^fold(checksum(ip[:20], 0)))
	ip[33] |= r.parts[len(r.parts)-1][33] & 0x08
	order.PutUint16(ip[36:], fold(checksum(ip[12:20], 6+uint64(r.length-20))))
	w.vec = append(w.vec[:0], out, first[r.end:])
	for _, p := range r.parts[1:] {
		w.vec = append(w.vec, p[r.end:])
	}
	return w.dev.writeVector(w.vec)
}

// Read one packet into frame.buf[header:]. A virtio-net header lands in
// front of it, where the frame header goes. Reports 0 for a packet to drop.
func (b *bond) readPacket(frame *packetFrame) (int, error) {
	if b.reorder.out.dev == nil {
		return b.tun.Read(frame.buf[header:])
	}
	n, err := b.tun.Read(frame.buf[header-vnetHeader:])
	if n -= vnetHeader; err != nil || n <= 0 {
		return 0, err
	}
	vnet, packet := frame.buf[header-vnetHeader:header], frame.buf[header:header+n]
	if vnet[1] != gsoNone {
		return 0, nil
	}
	if vnet[0]&vnetNeedsCsum != 0 {
		start := int(binary.NativeEndian.Uint16(vnet[6:]))
		at := start + int(binary.NativeEndian.Uint16(vnet[8:]))
		if at+2 > len(packet) {
			return 0, nil
		}
		order.PutUint16(packet[at:], ^fold(checksum(packet[start:], 0)))
	}
	return n, nil
}

// Data frames already buffered from one path, written in one pass through
// the reorder queue so that the TUN writer can combine their segments.
type inbound struct {
	arena   [1 << 16]byte
	used    int
	packets []arrival
}

type arrival struct {
	seq     uint64
	packet  []byte
	striped bool
}

func (in *inbound) room(n int) []byte { return in.arena[in.used : in.used+n] }

// Queue a packet, normally one from room.
func (in *inbound) add(seq uint64, packet []byte, striped bool) {
	in.packets = append(in.packets, arrival{seq, packet, striped})
	in.used += len(packet)
}

func (in *inbound) clear() {
	clear(in.packets)
	in.packets, in.used = in.packets[:0], 0
}

// Reports whether the next frame is data that the reader holds in full and
// the batch has room for. Anything else ends the burst.
func (in *inbound) more(reader *bufio.Reader) bool {
	if reader.Buffered() < header {
		return false
	}
	peek, _ := reader.Peek(header)
	field := order.Uint16(peek)
	kind, n := field&0xf000, int(field&0xfff)
	return (kind == 0 || kind == dataStriped) && n >= 20 && n <= mtu &&
		reader.Buffered() >= header+n && in.used+n <= len(in.arena)
}

// Move records that the TLS connection already holds into the reader, since
// each Read returns one record. A read deadline in the past fails before any
// system call. crypto/tls keeps a partial record after a timeout and does not
// treat the timeout as fatal. Reports whether the burst goes on.
func (l *lane) drain(reader *bufio.Reader, in *inbound, alive time.Time) bool {
	l.conn.SetReadDeadline(time.Unix(1, 0))
	reader.Peek(reader.Size())
	l.conn.SetReadDeadline(alive)
	return in.more(reader)
}

// Internet checksum (RFC 1071) of b added to sum, before folding.
func checksum(b []byte, sum uint64) uint64 {
	var carry uint64
	for len(b) >= 32 {
		sum, carry = bits.Add64(sum, order.Uint64(b), carry)
		sum, carry = bits.Add64(sum, order.Uint64(b[8:]), carry)
		sum, carry = bits.Add64(sum, order.Uint64(b[16:]), carry)
		sum, carry = bits.Add64(sum, order.Uint64(b[24:]), carry)
		b = b[32:]
	}
	for len(b) >= 8 {
		sum, carry = bits.Add64(sum, order.Uint64(b), carry)
		b = b[8:]
	}
	if len(b) > 0 {
		var tail [8]byte
		copy(tail[:], b)
		sum, carry = bits.Add64(sum, order.Uint64(tail[:]), carry)
	}
	sum, carry = bits.Add64(sum, 0, carry)
	return sum + carry
}

func fold(sum uint64) uint16 {
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return uint16(sum)
}

// For an IPv4 packet without options.
func tcpChecksumValid(p []byte) bool {
	return ^fold(checksum(p[20:], checksum(p[12:20], 6+uint64(len(p)-20)))) == 0
}
