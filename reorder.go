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
	pending  map[uint64][]byte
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
	clear(q.pending)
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
			q.pending = make(map[uint64][]byte)
		}
		q.pending[seq] = slices.Clone(packet)
		if len(q.pending) >= reorderLimit {
			return b.flushPending()
		}
		if q.timer == nil {
			q.deadline = time.Now().Add(reorderWait)
			var timer *time.Timer
			timer = time.AfterFunc(reorderWait, func() {
				q.Lock()
				defer q.Unlock()
				if q.timer != timer {
					return
				}
				if remaining := time.Until(q.deadline); remaining > 0 {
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
	for q.pending[q.next] != nil {
		if err := b.writePacket(q.pending[q.next]); err != nil {
			return err
		}
		delete(q.pending, q.next)
		q.next++
	}
	if q.timer != nil {
		if len(q.pending) == 0 {
			q.timer.Stop()
			q.timer = nil
		} else if advanced {
			q.deadline = time.Now().Add(reorderWait)
		}
	}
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
		if err := b.writePacket(q.pending[seq]); err != nil {
			return err
		}
		delete(q.pending, seq)
		q.next = max(q.next, seq+1)
	}
	return nil
}
