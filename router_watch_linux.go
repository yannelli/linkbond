package main

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"strings"
	"syscall"
	"time"
)

type routerWatch struct {
	routes, nft int
	bell        *os.File
	audit       time.Time
	files       map[string][]byte
	wanNames    map[string]string
	wanErr      error
}

func watchRouter() *routerWatch {
	const nftables = 7 // NFNLGRP_NFTABLES
	return &routerWatch{
		routes: watchNetlink(syscall.NETLINK_ROUTE, syscall.RTNLGRP_LINK, syscall.RTNLGRP_IPV4_IFADDR,
			syscall.RTNLGRP_IPV4_ROUTE, syscall.RTNLGRP_IPV4_RULE, syscall.RTNLGRP_IPV6_ROUTE, syscall.RTNLGRP_IPV6_RULE),
		nft: watchNetlink(syscall.NETLINK_NETFILTER, nftables),
		files: map[string][]byte{
			"/etc/config/linkbond": nil, "/etc/config/autosocks": nil,
			"/tmp/.uci/linkbond": nil, "/tmp/.uci/autosocks": nil,
		},
	}
}

func watchNetlink(protocol int, groups ...int) int {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, protocol)
	if err != nil {
		return -1
	}
	var addr syscall.SockaddrNetlink
	for _, group := range groups {
		addr.Groups |= 1 << (group - 1)
	}
	if err := syscall.Bind(fd, &addr); err != nil {
		syscall.Close(fd)
		return -1
	}
	return fd
}

// A second socket wakes the status loop when a link, address or route
// changes. The first socket still decides whether anything did.
func (w *routerWatch) alarm() <-chan struct{} {
	fd := watchNetlink(syscall.NETLINK_ROUTE, syscall.RTNLGRP_LINK, syscall.RTNLGRP_IPV4_IFADDR, syscall.RTNLGRP_IPV4_ROUTE)
	if fd < 0 {
		return nil
	}
	bell := os.NewFile(uintptr(fd), "netlink")
	w.bell = bell
	wake := make(chan struct{}, 1)
	go func() {
		var buf [1]byte
		for {
			if _, err := bell.Read(buf[:]); errors.Is(err, os.ErrClosed) {
				return
			} else if err != nil {
				time.Sleep(100 * time.Millisecond) // The kernel dropped notifications.
			}
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()
	return wake
}

func (w *routerWatch) close() {
	if w.bell != nil {
		w.bell.Close()
	}
	if w.routes >= 0 {
		syscall.Close(w.routes)
	}
	if w.nft >= 0 {
		syscall.Close(w.nft)
	}
}

// A datagram invalidates the snapshot regardless of its contents. Drain on the
// status tick so our own changes get one follow-up check, never a busy loop.
func netlinkChanged(fd int) bool {
	if fd < 0 {
		return true
	}
	var buf [1]byte
	for i := 0; i < 256; i++ {
		_, err := syscall.Read(fd, buf[:])
		if err == syscall.EAGAIN {
			return i != 0
		}
		if err != nil {
			return true // Includes lost notifications (ENOBUFS).
		}
	}
	return true
}

func (w *routerWatch) changed(now time.Time) bool {
	routes := netlinkChanged(w.routes)
	nft := netlinkChanged(w.nft)
	dirty := routes || nft
	if !now.Before(w.audit) {
		w.audit = now.Add(30 * time.Second)
		dirty = true
	}
	// UCI replaces files on commit and can stage changes in /tmp/.uci.
	for path, previous := range w.files {
		data, err := os.ReadFile(path)
		if err != nil && (!os.IsNotExist(err) || path == "/etc/config/linkbond") {
			dirty = true
		}
		if (previous == nil) != (data == nil) || !bytes.Equal(previous, data) {
			w.files[path] = data
			dirty = true
		}
	}
	return dirty
}

// Multi-WAN can assign a logical name after the kernel reports a new device.
func (w *routerWatch) wanChanged(path string) bool {
	data, err := os.ReadFile(path)
	w.wanErr = err
	if err != nil {
		return true
	}
	names := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 5 {
			names[parts[1]] = parts[0]
		}
	}
	changed := !maps.Equal(names, w.wanNames)
	w.wanNames = names
	return changed
}
