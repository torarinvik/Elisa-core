//go:build darwin || freebsd || linux

package main

import "syscall"

// detachedServerAttributes starts the retained server in its own session, so it
// outlives the invocation that started it and that invocation's terminal.
func detachedServerAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
