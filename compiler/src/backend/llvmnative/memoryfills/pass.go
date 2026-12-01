//go:build cgo

// Package memoryfills builds the constant-byte fill pass independently of
// the other LLVM wrappers.
package memoryfills

/*
#cgo darwin,arm64 CXXFLAGS: -std=c++17 -I/opt/homebrew/opt/llvm/include
#cgo darwin,arm64 LDFLAGS: -L/opt/homebrew/opt/llvm/lib -lLLVM
#cgo darwin,amd64 CXXFLAGS: -std=c++17 -I/usr/local/opt/llvm/include
#cgo darwin,amd64 LDFLAGS: -L/usr/local/opt/llvm/lib -lLLVM
#cgo linux CXXFLAGS: -std=c++17 -I/usr/lib/llvm-23/include -I/usr/include -I/usr/lib/llvm-22/include -I/usr/lib/llvm-21/include -I/usr/lib/llvm-20/include -I/usr/lib/llvm-19/include -I/usr/lib/llvm-18/include -I/usr/lib/llvm-17/include -I/usr/lib/llvm-16/include -I/usr/lib/llvm-15/include
#cgo linux LDFLAGS: -L/usr/lib/llvm-23/lib -Wl,-rpath,/usr/lib/llvm-23/lib -L/usr/lib/llvm-22/lib -L/usr/lib/llvm-21/lib -L/usr/lib/llvm-20/lib -L/usr/lib/llvm-19/lib -L/usr/lib/llvm-18/lib -L/usr/lib/llvm-17/lib -L/usr/lib/llvm-16/lib -L/usr/lib/llvm-15/lib -lLLVM
#cgo windows,amd64 CXXFLAGS: -std=c++17 -IC:/msys64/mingw64/include
#cgo windows,arm64 CXXFLAGS: -std=c++17 -IC:/msys64/clangarm64/include
#cgo windows,amd64 LDFLAGS: -LC:/msys64/mingw64/lib
#cgo windows,arm64 LDFLAGS: -LC:/msys64/clangarm64/lib
struct LLVMOpaqueModule;
unsigned elisacoreExpandSmallZeroFills(struct LLVMOpaqueModule *);
*/
import "C"

import "unsafe"

// ExpandConstantByteFills specializes fills whose lengths are small at runtime.
func ExpandConstantByteFills(module unsafe.Pointer) int {
	return int(C.elisacoreExpandSmallZeroFills((*C.struct_LLVMOpaqueModule)(module)))
}
