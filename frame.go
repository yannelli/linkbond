package main

import (
	"sync"
	"sync/atomic"
	"time"
)

// Each writer and repair entry owns a reference. A receipt can retire the
// repair entry while the original writer is still using the frame.
type packetFrame struct {
	refs atomic.Int32
	n    int
	at   time.Time    // Arrival from the TUN device or, while held for reordering, from a path.
	next *packetFrame // Link in a flow queue.
	thin bool         // From a low-rate flow.
	solo bool         // A copy that only one path carries, so UDP resends it when lost.
	done bool         // Already written while its reorder slot is still occupied.
	seq  uint32       // Inner TCP sequence range of a held segment.
	end  uint32
	buf  [header + mtu + 1]byte
}

var frames = sync.Pool{New: func() any { return new(packetFrame) }}

func getFrame(n int) *packetFrame {
	f := frames.Get().(*packetFrame)
	f.refs.Store(1)
	f.n, f.thin, f.solo, f.done, f.next = n, false, false, false, nil
	return f
}

func (f *packetFrame) retain() *packetFrame {
	f.refs.Add(1)
	return f
}

func (f *packetFrame) release() {
	if f.refs.Add(-1) == 0 {
		frames.Put(f)
	}
}

func (f *packetFrame) bytes() []byte { return f.buf[:header+f.n] }
