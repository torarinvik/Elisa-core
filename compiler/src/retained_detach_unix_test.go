//go:build darwin || freebsd || linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
)

// A process that outlives this one must not keep a file this process inherited: a lock on it
// would stay held.
func TestServerDoesNotInheritOpenFiles(t *testing.T) {
	inherited, err := syscall.Open(t.TempDir(), syscall.O_RDONLY, 0) // Without O_CLOEXEC, as an inherited file.
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(inherited)
	childSeesFile := func() bool {
		child := exec.Command("/bin/sh", "-c", `test -e "/dev/fd/$0"`, strconv.Itoa(inherited))
		child.Env = os.Environ()
		return child.Run() == nil
	}
	if !childSeesFile() {
		t.Fatal("the control child should inherit the file")
	}
	keepInheritedFilesFromServer()
	if childSeesFile() {
		t.Fatal("the child still inherits the file")
	}
}
