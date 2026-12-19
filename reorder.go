package main

import (
	"log"
	"slices"
	"sync"
	"time"
)

const (
	reorderLimit = 2048
	reorderWait  = 150 * time.Millisecond
)

type reorderQueue struct {
	sync.Mutex
	next     uint64
	pending  map[uint64]*packetFrame
	timer    *time.Timer
	deadline time.Time
}

func (q *reorderQueue) reset() {
	q.Lock()
	defer q.Unlock()
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	q.next = 1
	for seq, frame := range q.pending {
		frame.release()
		delete(q.pending, seq)
	}
}

func (b *bond) writePacket(packet []byte) error {
	if _, err := b.tun.Write(packet); err != nil {
		return err
	}
	b.rx.Add(uint64(len(packet)))
	return nil
}

// Only striped traffic waits for missing sequences. Bound both memory and
// delay so a failed path cannot block the remaining paths or an idle stream.
func (b *bond) output(seq uint64, packet []byte, striped bool) error {
	q := &b.reorder
	if striped && seq > q.next {
		if q.pending == nil {
			q.pending = make(map[uint64]*packetFrame)
		}
		frame := getFrame(len(packet))
		copy(frame.buf[:], packet)
		q.pending[seq] = frame
		if len(q.pending) >= reorderLimit {
			return b.flushPending()
		}
		if len(q.pending) == 1 {
			q.deadline = time.Now().Add(reorderWait)
		}
		// A short gap often closes before the next gap starts. Share the
		// outstanding timer until it fires, even if the queue briefly empties.
		if q.timer == nil {
			var timer *time.Timer
			timer = time.AfterFunc(reorderWait, func() {
				q.Lock()
				defer q.Unlock()
				if q.timer != timer {
					return
				}
				if len(q.pending) == 0 {
					q.timer = nil
				} else if remaining := time.Until(q.deadline); remaining > 0 {
					timer.Reset(remaining)
				} else if err := b.flushPending(); err != nil {
					log.Print(err)
				}
			})
			q.timer = timer
		}
		return nil
	}
	if !striped && len(q.pending) > 0 {
		if err := b.flushPending(); err != nil {
			return err
		}
	}
	if err := b.writePacket(packet); err != nil {
		return err
	}
	advanced := seq >= q.next
	q.next = max(q.next, seq+1)
	for len(q.pending) > 0 && q.pending[q.next] != nil {
		if err := b.writePending(q.next); err != nil {
			return err
		}
		q.next++
	}
	if advanced && len(q.pending) > 0 {
		q.deadline = time.Now().Add(reorderWait)
	}
	return nil
}

func (b *bond) writePending(seq uint64) error {
	q := &b.reorder
	frame := q.pending[seq]
	if err := b.writePacket(frame.buf[:frame.n]); err != nil {
		return err
	}
	delete(q.pending, seq)
	frame.release()
	return nil
}

func (b *bond) flushPending() error {
	q := &b.reorder
	if q.timer != nil {
		q.timer.Stop()
		q.timer = nil
	}
	seqs := make([]uint64, 0, len(q.pending))
	for seq := range q.pending {
		seqs = append(seqs, seq)
	}
	slices.Sort(seqs)
	for _, seq := range seqs {
		if err := b.writePending(seq); err != nil {
			return err
		}
		q.next = max(q.next, seq+1)
	}
	return nil
}
