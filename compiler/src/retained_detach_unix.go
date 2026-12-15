//go:build darwin || freebsd || linux

package main

import (
	"os"
	"strconv"
	"syscall"
)

// detachedServerAttributes starts the retained server in its own session, so it
// outlives the invocation that started it and that invocation's terminal.
func detachedServerAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

// keepInheritedFilesFromServer stops the server from inheriting the files this process was
// started with, other than the standard streams. The server outlives this process, so an
// inherited lock, such as one that bounds how many builds run at once, would stay held.
func keepInheritedFilesFromServer() {
	open, err := os.ReadDir("/dev/fd")
	if err != nil {
		return
	}
	for _, file := range open {
		if number, err := strconv.Atoi(file.Name()); err == nil && number > 2 {
			syscall.CloseOnExec(number)
		}
	}
}
