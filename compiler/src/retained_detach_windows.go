//go:build windows

package main

import "syscall"

const detachedProcess = 0x00000008 // DETACHED_PROCESS: no console to inherit

// detachedServerAttributes starts the retained server without a console and in
// its own process group, so closing the starting console does not stop it.
func detachedServerAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}
}

// keepInheritedFilesFromServer has nothing to do here: Go passes a child only the files its
// command names.
func keepInheritedFilesFromServer() {}
