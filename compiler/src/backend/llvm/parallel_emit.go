//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Target.h>
#include "parallel_emit.h"

static LLVMBool elisacorePartInitNativeTarget(void) { return LLVMInitializeNativeTarget(); }
static LLVMBool elisacorePartInitNativeAsmPrinter(void) { return LLVMInitializeNativeAsmPrinter() || LLVMInitializeNativeAsmParser(); }
static void elisacorePartInitAllTargets(void) {
	LLVMInitializeAllTargetInfos();
	LLVMInitializeAllTargets();
	LLVMInitializeAllTargetMCs();
	LLVMInitializeAllAsmPrinters();
	LLVMInitializeAllAsmParsers();
}
*/
import "C"

// PartInitNativeTarget calls elisacorePartInitNativeTarget.
func PartInitNativeTarget() Bool {
	return C.elisacorePartInitNativeTarget()
}

// PartInitNativeAsmPrinter calls elisacorePartInitNativeAsmPrinter.
func PartInitNativeAsmPrinter() Bool {
	return C.elisacorePartInitNativeAsmPrinter()
}

// PartInitAllTargets calls elisacorePartInitAllTargets.
func PartInitAllTargets() {
	C.elisacorePartInitAllTargets()
}

// ConfigureSelectiveScheduler calls elisacoreConfigureSelectiveScheduler.
func ConfigureSelectiveScheduler() {
	C.elisacoreConfigureSelectiveScheduler()
}

// OptimizePartitionToBitcode calls elisacoreOptimizePartitionToBitcode.
func OptimizePartitionToBitcode(char *Char, int Int, int2 Int, char2 *Char, longLong LongLong, char3 *Char, char4 *Char, char5 *Char, char6 *Char, char7 **Char) Int {
	return C.elisacoreOptimizePartitionToBitcode(char, int, int2, char2, longLong, char3, char4, char5, char6, char7)
}

// PartitionWorker calls elisacorePartitionWorker.
func PartitionWorker(char *Char, int Int, int2 Int, char2 *Char, longLong LongLong, char3 *Char, char4 *Char, char5 *Char, char6 *Char, char7 **Char) Int {
	return C.elisacorePartitionWorker(char, int, int2, char2, longLong, char3, char4, char5, char6, char7)
}

// PartitionPrepare calls elisacorePartitionPrepare.
func PartitionPrepare(module ModuleRef, int Int, longLong LongLong, char *Char) Int {
	return C.elisacorePartitionPrepare(module, int, longLong, char)
}
