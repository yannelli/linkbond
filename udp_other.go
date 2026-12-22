//go:build !linux

package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

func listenDatagrams(ctx context.Context, address string) (*datagramServer, error) {
	pc, err := (&net.ListenConfig{}).ListenPacket(ctx, "udp4", address)
	if err != nil {
		return nil, err
	}
	return newDatagramServer(pc.(*net.UDPConn)), nil
}

func replyControl(netip.Addr) []byte { return nil }

func writeDatagram(conn *net.UDPConn, buf []byte, peer *datagramPeer) error {
	_, err := conn.WriteToUDPAddrPort(buf, peer.addr)
	return err
}

// One datagram per call where recvmmsg and sendmmsg do not exist.
type datagramBatch struct {
	conn  *net.UDPConn
	bufs  [][]byte
	sizes []int
	peers []datagramPeer
}

func newDatagramBatch(conn *net.UDPConn, count, size int) *datagramBatch {
	b := &datagramBatch{conn: conn, bufs: make([][]byte, count), sizes: make([]int, count), peers: make([]datagramPeer, count)}
	for i := range b.bufs {
		b.bufs[i] = make([]byte, size)
	}
	return b
}

func (b *datagramBatch) read() (int, error) {
	n, from, err := b.conn.ReadFromUDPAddrPort(b.bufs[0])
	if err != nil {
		return 0, err
	}
	b.sizes[0], b.peers[0] = n, datagramPeer{addr: from}
	return 1, nil
}

func (b *datagramBatch) write(count int, peer *datagramPeer) error {
	for i := range count {
		var err error
		if peer == nil {
			_, err = b.conn.Write(b.bufs[i][:b.sizes[i]])
		} else {
			_, err = b.conn.WriteToUDPAddrPort(b.bufs[i][:b.sizes[i]], peer.addr)
		}
		if errors.Is(err, net.ErrClosed) {
			return err
		}
	}
	return nil
}
