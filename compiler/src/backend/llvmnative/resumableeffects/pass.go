//go:build cgo

// Package resumableeffects gives the functions generated for resumable effect handlers
// their meaning: suspended computations become coroutines.
package resumableeffects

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
#include <stdlib.h>
struct LLVMOpaqueModule;
struct LLVMOpaqueValue;
struct LLVMOpaqueBasicBlock;
void elisacoreMarkResumableFrameArena(struct LLVMOpaqueValue *);
void elisacoreMarkIndirectResumableCall(struct LLVMOpaqueValue *);
unsigned elisacoreSuspendingCalls(struct LLVMOpaqueValue *, struct LLVMOpaqueValue **, unsigned);
struct LLVMOpaqueBasicBlock *elisacoreGuardSuspension(struct LLVMOpaqueValue *, struct LLVMOpaqueBasicBlock **);
char *elisacoreLowerResumableEffects(struct LLVMOpaqueModule *);
*/
import "C"

import (
	"errors"
	"unsafe"
)

// SuspendingCalls returns the calls in function that can suspend it and have no guard yet.
func SuspendingCalls(function unsafe.Pointer) []unsafe.Pointer {
	fn := (*C.struct_LLVMOpaqueValue)(function)
	count := C.elisacoreSuspendingCalls(fn, nil, 0)
	if count == 0 {
		return nil
	}
	calls := make([]unsafe.Pointer, count)
	C.elisacoreSuspendingCalls(fn, (**C.struct_LLVMOpaqueValue)(unsafe.Pointer(&calls[0])), count)
	return calls
}

// MarkFrameArena associates an entry-block arena with the coroutine's cleanup.
func MarkFrameArena(alloca unsafe.Pointer) {
	C.elisacoreMarkResumableFrameArena((*C.struct_LLVMOpaqueValue)(alloca))
}

// MarkIndirectCall records that the target uses the coroutine entry ABI.
func MarkIndirectCall(call unsafe.Pointer) {
	C.elisacoreMarkIndirectResumableCall((*C.struct_LLVMOpaqueValue)(call))
}

// GuardSuspension ends the call's block by asking whether the suspended function is being
// cancelled. It returns the block that must leave the function when it is, and the block
// that holds what followed the call.
func GuardSuspension(call unsafe.Pointer) (cancelled, continuation unsafe.Pointer) {
	var following *C.struct_LLVMOpaqueBasicBlock
	left := C.elisacoreGuardSuspension((*C.struct_LLVMOpaqueValue)(call), &following)
	return unsafe.Pointer(left), unsafe.Pointer(following)
}

// Lower replaces every resumable function and placeholder of module. It must run on code
// as it was generated, before any optimization.
func Lower(module unsafe.Pointer) error {
	refusal := C.elisacoreLowerResumableEffects((*C.struct_LLVMOpaqueModule)(module))
	if refusal == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(refusal))
	return errors.New(C.GoString(refusal))
}
