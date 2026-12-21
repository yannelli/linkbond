//go:build !linux

package main

import "io"

func (w *tunWriter) setup(tun io.ReadWriter) { w.plain = tun }
