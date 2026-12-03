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
#include <llvm-c/Core.h>
#include <llvm-c/Error.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>
#include "parallel_emit.h"
unsigned elisacorePeelSmallValidationLoops(LLVMModuleRef Module);
unsigned elisacoreInlineSmallRecursion(LLVMModuleRef Module);
unsigned elisacorePredicatePrivateBitUpdates(LLVMModuleRef Module);
unsigned elisacoreSinkPrivateInitializations(LLVMModuleRef Module);
static LLVMTargetMachineRef elisacoreCreateTargetMachineForOpt(
	LLVMTargetRef Target,
	char *Triple,
	char *CPU,
	char *Features,
	int OptimizationLevel) {
	return LLVMCreateTargetMachine(
		Target,
		Triple,
		CPU,
		Features,
		OptimizationLevel == 0 ? LLVMCodeGenLevelNone :
            OptimizationLevel == 3 ? LLVMCodeGenLevelAggressive : LLVMCodeGenLevelDefault,
		LLVMRelocDefault,
		LLVMCodeModelDefault);
}

static void elisacoreDisposeLLVMErrorMessage(char *ErrMsg) {
	if (ErrMsg != NULL) {
		LLVMDisposeErrorMessage(ErrMsg);
	}
}

*/
import "C"

import (
	"strings"
)

func DisposeLLVMMessage(message *Char, fallback string) string {
	if message == nil {
		return fallback
	}
	text := strings.TrimSpace(C.GoString(message))
	C.LLVMDisposeMessage(message)
	if text == "" {
		return fallback
	}
	return text
}

func DisposeLLVMErrorMessage(message *Char, fallback string) string {
	if message == nil {
		return fallback
	}
	text := strings.TrimSpace(C.GoString(message))
	C.elisacoreDisposeLLVMErrorMessage(message)
	if text == "" {
		return fallback
	}
	return text
}

func UnrollNestedScans(module ModuleRef) int {
	return int(C.elisacoreUnrollNestedScans(module))
}

func UnrollGuardedReductionsForTest(module ModuleRef) int {
	return int(C.elisacoreUnrollGuardedReductions(module))
}

func PeelSmallValidationLoops(module ModuleRef) int {
	return int(C.elisacorePeelSmallValidationLoops(module))
}

func ElideScratchPrefixInitializers(module ModuleRef) int {
	return int(C.elisacoreElideScratchPrefixInitializers(module))
}

func ScratchPrefixSupported() bool {
	return C.elisacoreScratchPrefixSupported() != 0
}

func InlineSmallRecursion(module ModuleRef) int {
	return int(C.elisacoreInlineSmallRecursion(module))
}

func PredicatePrivateBitUpdates(module ModuleRef) int {
	return int(C.elisacorePredicatePrivateBitUpdates(module))
}

func UpperBoundUnrollLimit() int { return int(C.elisacoreUpperBoundUnrollLimit()) }

func SinkPrivateInitializations(module ModuleRef) int {
	return int(C.elisacoreSinkPrivateInitializations(module))
}

type TargetDataRef = C.LLVMTargetDataRef

type ByteOrdering = C.enum_LLVMByteOrdering

const LittleEndian = C.LLVMLittleEndian

func ByteOrder(target TargetDataRef) ByteOrdering {
	return C.LLVMByteOrder(target)
}

func ABISizeOfType(target TargetDataRef, typ TypeRef) UnsignedLongLong {
	return C.LLVMABISizeOfType(target, typ)
}

type TargetMachineRef = C.LLVMTargetMachineRef

func DisposeTargetData(target TargetDataRef) {
	C.LLVMDisposeTargetData(target)
}

func DisposeTargetMachine(target TargetMachineRef) {
	C.LLVMDisposeTargetMachine(target)
}

// TargetRef is C's LLVMTargetRef.
type TargetRef = C.LLVMTargetRef

// GetTargetFromTriple calls LLVMGetTargetFromTriple.
func GetTargetFromTriple(triple *Char, target *TargetRef, errorMessage **Char) Bool {
	return C.LLVMGetTargetFromTriple(triple, target, errorMessage)
}

// CreateTargetMachineForOpt calls elisacoreCreateTargetMachineForOpt.
func CreateTargetMachineForOpt(target TargetRef, triple *Char, cpu *Char, features *Char, optimizationLevel Int) TargetMachineRef {
	return C.elisacoreCreateTargetMachineForOpt(target, triple, cpu, features, optimizationLevel)
}

// CreateTargetDataLayout calls LLVMCreateTargetDataLayout.
func CreateTargetDataLayout(target TargetMachineRef) TargetDataRef {
	return C.LLVMCreateTargetDataLayout(target)
}

// CopyStringRepOfTargetData calls LLVMCopyStringRepOfTargetData.
func CopyStringRepOfTargetData(td TargetDataRef) *Char {
	return C.LLVMCopyStringRepOfTargetData(td)
}

// SetDataLayout calls LLVMSetDataLayout.
func SetDataLayout(module ModuleRef, dataLayoutStr *Char) {
	C.LLVMSetDataLayout(module, dataLayoutStr)
}

// SetTarget calls LLVMSetTarget.
func SetTarget(module ModuleRef, triple *Char) {
	C.LLVMSetTarget(module, triple)
}

// PointerSizeForAS calls LLVMPointerSizeForAS.
func PointerSizeForAS(td TargetDataRef, as Unsigned) Unsigned {
	return C.LLVMPointerSizeForAS(td, as)
}

// GetHostCPUName calls LLVMGetHostCPUName.
func GetHostCPUName() *Char {
	return C.LLVMGetHostCPUName()
}

// GetHostCPUFeatures calls LLVMGetHostCPUFeatures.
func GetHostCPUFeatures() *Char {
	return C.LLVMGetHostCPUFeatures()
}
