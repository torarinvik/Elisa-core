//go:build !darwin && !freebsd && !linux && !windows

package main

import "syscall"

// detachedServerAttributes leaves the retained server attached where the host
// has no portable way to detach it.
func detachedServerAttributes() *syscall.SysProcAttr {
	return nil
}
