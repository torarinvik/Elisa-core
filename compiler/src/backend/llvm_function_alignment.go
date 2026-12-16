//go:build cgo

package backend

import (
	"runtime"
	"strings"

	"elisacore/src/backend/llvm"
)

// closureTagAlignment leaves the low bit of every function address clear. A
// function value with that bit set is a closure (tagLambdaClosurePointer).
const closureTagAlignment = 2

// alignFunctionsForClosureTags keeps every function this module defines at an
// even address. x86 instructions may start at any byte, and LLVM packs small
// functions there without padding, so a plain function at an odd address was
// called as if it were a closure. Other targets align their instructions to at
// least two bytes. Declarations stay as they are: their definitions decide.
func (g *llvmGenerator) alignFunctionsForClosureTags(targetTriple string) {
	if !targetIsX86(targetTriple) {
		return
	}
	for fn := llvm.GetFirstFunction(g.module); fn != nil; fn = llvm.GetNextFunction(fn) {
		if llvm.CountBasicBlocks(fn) != 0 {
			llvm.SetAlignment(fn, closureTagAlignment)
		}
	}
}

// targetIsX86 reports whether targetTriple names an x86 processor. The empty
// triple names the host.
func targetIsX86(targetTriple string) bool {
	arch, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(targetTriple)), "-")
	switch arch {
	case "":
		return runtime.GOARCH == "amd64" || runtime.GOARCH == "386"
	case "x86_64", "x86_64h", "amd64", "i386", "i486", "i586", "i686", "x86":
		return true
	}
	return false
}
