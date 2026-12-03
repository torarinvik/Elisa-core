//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/BitReader.h>
#include <llvm-c/BitWriter.h>
#include <llvm-c/Core.h>
#include "parallel_emit.h"
#include <llvm-c/TargetMachine.h>
LLVMMemoryBufferRef elisacoreWriteOptimizedBitcodePreservingUses(LLVMModuleRef module);
int elisacoreRestoreOptimizedIntrinsicProgress(LLVMModuleRef module);
static LLVMMemoryBufferRef elisacoreOptimizedCacheBuffer(const char *data, size_t size) {
 return LLVMCreateMemoryBufferWithMemoryRangeCopy(data, size, "optimized-cache");
}
*/
import "C"

// OptimizedCacheBuffer calls elisacoreOptimizedCacheBuffer.
func OptimizedCacheBuffer(data *Char, size Size) MemoryBufferRef {
	return C.elisacoreOptimizedCacheBuffer(data, size)
}

// RestoreOptimizedIntrinsicProgress calls elisacoreRestoreOptimizedIntrinsicProgress.
func RestoreOptimizedIntrinsicProgress(module ModuleRef) Int {
	return C.elisacoreRestoreOptimizedIntrinsicProgress(module)
}

// GetModuleIdentifier calls LLVMGetModuleIdentifier.
func GetModuleIdentifier(module ModuleRef, length *Size) *Char {
	return C.LLVMGetModuleIdentifier(module, length)
}

// SetModuleIdentifier calls LLVMSetModuleIdentifier.
func SetModuleIdentifier(module ModuleRef, ident *Char, length Size) {
	C.LLVMSetModuleIdentifier(module, ident, length)
}

// WriteOptimizedBitcodePreservingUses calls elisacoreWriteOptimizedBitcodePreservingUses.
func WriteOptimizedBitcodePreservingUses(module ModuleRef) MemoryBufferRef {
	return C.elisacoreWriteOptimizedBitcodePreservingUses(module)
}

// LateO3Pipeline is C's ELISACORE_LATE_O3_PIPELINE.
const LateO3Pipeline = C.ELISACORE_LATE_O3_PIPELINE
