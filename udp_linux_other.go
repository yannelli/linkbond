//go:build linux && !amd64

package main

import "syscall"

const sysSendmmsg = syscall.SYS_SENDMMSG
