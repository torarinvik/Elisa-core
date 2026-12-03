// Command compilereuse is the -toolexec program of the Stage0 build. It runs the Go tool it
// is given, except that a compile whose inputs match an earlier compile reuses that compile's
// archive. See package elisacore/internal/compilereuse.
package main

import (
	"os"

	"elisacore/internal/compilereuse"
)

func main() {
	os.Exit(compilereuse.Run(os.Args[1:]))
}
