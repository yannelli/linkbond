//go:build !linux

package main

import "syscall"

func kernelState(syscall.RawConn) (kernelInfo, bool) { return kernelInfo{}, false }
