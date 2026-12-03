// Package llvm is the backend's interface to LLVM's C API, to the C helpers in this
// directory, and to the C++ passes the llvmnative packages link in. The rest of the
// backend makes no cgo calls of its own, so an edit to it compiles no C.
package llvm
