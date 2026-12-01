//go:build cgo

package backend

/*
#cgo darwin,arm64 CFLAGS: -I/opt/homebrew/opt/llvm/include
#cgo darwin,arm64 LDFLAGS: -L/opt/homebrew/opt/llvm/lib -lLLVM
#cgo darwin,amd64 CFLAGS: -I/usr/local/opt/llvm/include
#cgo darwin,amd64 LDFLAGS: -L/usr/local/opt/llvm/lib -lLLVM
#cgo linux CFLAGS: -I/usr/lib/llvm-23/include -I/usr/include -I/usr/lib/llvm-22/include -I/usr/lib/llvm-21/include -I/usr/lib/llvm-20/include -I/usr/lib/llvm-19/include -I/usr/lib/llvm-18/include -I/usr/lib/llvm-17/include -I/usr/lib/llvm-16/include -I/usr/lib/llvm-15/include
#cgo linux LDFLAGS: -L/usr/lib/llvm-23/lib -Wl,-rpath,/usr/lib/llvm-23/lib -L/usr/lib/llvm-22/lib -L/usr/lib/llvm-21/lib -L/usr/lib/llvm-20/lib -L/usr/lib/llvm-19/lib -L/usr/lib/llvm-18/lib -L/usr/lib/llvm-17/lib -L/usr/lib/llvm-16/lib -L/usr/lib/llvm-15/lib -lLLVM
#cgo windows,amd64 CFLAGS: -IC:/msys64/mingw64/include
#cgo windows,arm64 CFLAGS: -IC:/msys64/clangarm64/include
#cgo windows,amd64 LDFLAGS: -LC:/msys64/mingw64/lib
#cgo windows,arm64 LDFLAGS: -LC:/msys64/clangarm64/lib
#include <stdlib.h>
#include <llvm-c/Analysis.h>
#include <llvm-c/Core.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>
*/
import "C"

import (
	"fmt"
	"os"
	"strings"
)

func (g *llvmGenerator) verify() error {
	if g.verifyObserver != nil {
		g.verifyObserver()
	}
	var message *C.char
	status := C.LLVMVerifyModule(g.module, C.LLVMReturnStatusAction, &message)
	if status == 0 {
		if message != nil {
			C.LLVMDisposeMessage(message)
		}
		return nil
	}
	errText := "LLVM module verification failed"
	if message != nil {
		errText = strings.TrimSpace(C.GoString(message))
		C.LLVMDisposeMessage(message)
	}
	if os.Getenv("ELISACORE_DUMP_MODULE_ON_VERIFY_FAILURE") == "1" {
		fmt.Fprintln(os.Stderr, g.printModule())
	}
	// The verifier message names IR values but no source location. Re-verify each
	// function to at least name the failing function(s) so the error can be traced
	// back to a source definition.
	var failing []string
	for fn := C.LLVMGetFirstFunction(g.module); fn != nil; fn = C.LLVMGetNextFunction(fn) {
		if C.LLVMCountBasicBlocks(fn) == 0 {
			continue
		}
		if C.LLVMVerifyFunction(fn, C.LLVMReturnStatusAction) != 0 {
			var nameLen C.size_t
			name := C.GoString(C.LLVMGetValueName2(fn, &nameLen))
			failing = append(failing, name)
		}
	}
	if len(failing) > 0 {
		errText = fmt.Sprintf("%s\nin function(s): %s", errText, strings.Join(failing, ", "))
	}
	return fmt.Errorf("%s", errText)
}
func (g *llvmGenerator) printModule() string {
	text := C.LLVMPrintModuleToString(g.module)
	defer C.LLVMDisposeMessage(text)
	return C.GoString(text)
}
