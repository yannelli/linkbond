package main

import (
	"sync"
	"sync/atomic"
)

// Each writer and repair entry owns a reference. A receipt can retire the
// repair entry while the original writer is still using the frame.
type packetFrame struct {
	refs atomic.Int32
	n    int
	buf  [header + mtu + 1]byte
}

var frames = sync.Pool{New: func() any { return new(packetFrame) }}

func getFrame(n int) *packetFrame {
	f := frames.Get().(*packetFrame)
	f.refs.Store(1)
	f.n = n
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
