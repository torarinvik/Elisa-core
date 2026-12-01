//go:build cgo && !elisac_full_debug

package llvmnative

// The LLVM C++ wrapper unity file is built with line tables only by default. This keeps
// file:line in backtraces and skips variable debug info, which shortens the cold Stage0
// build. cgo's default CXXFLAGS already carry -g, and the last debug option wins, so this
// directive overrides it. `-g1` means line tables only to both clang and GCC, so the build
// works with either as the C++ compiler. Build with `-tags elisac_full_debug` (Makefile:
// ELISAC_FULL_DEBUG=true) to keep the full -g from cgo's defaults.

/*
#cgo CXXFLAGS: -g1
*/
import "C"
