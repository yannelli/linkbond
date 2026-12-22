package main

import (
	"bytes"
	"net"
	"net/netip"
	"testing"
	"time"
)

// recvmmsg and sendmmsg move several datagrams, with and without a peer
// address, and report the address each one was sent to.
func TestDatagramBatch(t *testing.T) {
	server, err := listenDatagrams(t.Context(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.conn.Close()
	conn, err := net.DialUDP("udp4", nil, server.conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	out := newDatagramBatch(conn, 4, datagramMax)
	for i := range 3 {
		out.sizes[i] = copy(out.bufs[i], bytes.Repeat([]byte{byte(i + 1)}, 100*(i+1)))
	}
	if err := out.write(3, nil); err != nil {
		t.Fatal(err)
	}
	in := newDatagramBatch(server.conn, 8, 2048)
	got := 0
	server.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for got < 3 {
		n, err := in.read()
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			if in.sizes[i] != 100*(got+1) || in.bufs[i][0] != byte(got+1) {
				t.Fatalf("datagram %d: %d bytes", got, in.sizes[i])
			}
			if in.peers[i].addr != conn.LocalAddr().(*net.UDPAddr).AddrPort() || in.peers[i].local != netip.MustParseAddr("127.0.0.1") {
				t.Fatalf("from %v to %v", in.peers[i].addr, in.peers[i].local)
			}
			got++
		}
	}
	// Replies to that address, from the address the client used. Three
	// datagrams of one size and a shorter one go out as one GSO send.
	peer := in.peers[0]
	peer.oob = replyControl(peer.local)
	back := newDatagramBatch(server.conn, 4, datagramMax)
	sizes := []int{500, 500, 500, 120}
	for i, size := range sizes {
		back.sizes[i] = copy(back.bufs[i], bytes.Repeat([]byte{byte(i)}, size))
	}
	if err := back.write(len(sizes), &peer); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	reply := newDatagramBatch(conn, 4, 2048)
	for got = 0; got < len(sizes); {
		n, err := reply.read()
		if err != nil {
			t.Fatal(err)
		}
		for i := range n {
			if reply.sizes[i] != sizes[got] || reply.bufs[i][0] != byte(got) {
				t.Fatalf("reply %d: %d bytes", got, reply.sizes[i])
			}
			if reply.peers[i].addr != server.conn.LocalAddr().(*net.UDPAddr).AddrPort() {
				t.Fatalf("reply from %v", reply.peers[i].addr)
			}
			got++
		}
	}
	if back.noGSO {
		t.Log("the loopback route refused GSO")
	}
}
