//go:build cgo

package llvm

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

// VerifyModule calls LLVMVerifyModule.
func VerifyModule(module ModuleRef, action VerifierFailureAction, outMessage **Char) Bool {
	return C.LLVMVerifyModule(module, action, outMessage)
}

// ReturnStatusAction is C's LLVMReturnStatusAction.
const ReturnStatusAction = C.LLVMReturnStatusAction

// VerifyFunction calls LLVMVerifyFunction.
func VerifyFunction(function ValueRef, action VerifierFailureAction) Bool {
	return C.LLVMVerifyFunction(function, action)
}

// GetValueName2 calls LLVMGetValueName2.
func GetValueName2(value ValueRef, length *Size) *Char {
	return C.LLVMGetValueName2(value, length)
}

// PrintModuleToString calls LLVMPrintModuleToString.
func PrintModuleToString(module ModuleRef) *Char {
	return C.LLVMPrintModuleToString(module)
}
