//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/BitReader.h>
#include <llvm-c/BitWriter.h>
#include "parallel_emit.h"
*/
import "C"

// CreateMemoryBufferWithContentsOfFile calls LLVMCreateMemoryBufferWithContentsOfFile.
func CreateMemoryBufferWithContentsOfFile(path *Char, outMemBuf *MemoryBufferRef, outMessage **Char) Bool {
	return C.LLVMCreateMemoryBufferWithContentsOfFile(path, outMemBuf, outMessage)
}

// ParseBitcodeInContext2 calls LLVMParseBitcodeInContext2.
func ParseBitcodeInContext2(context ContextRef, memoryBuffer MemoryBufferRef, outModule *ModuleRef) Bool {
	return C.LLVMParseBitcodeInContext2(context, memoryBuffer, outModule)
}

// NativeFragmentOwners calls elisacoreNativeFragmentOwners.
func NativeFragmentOwners(module ModuleRef, int Int, size *Size) *LongLong {
	return C.elisacoreNativeFragmentOwners(module, int, size)
}

// CloneObjectPartitionPrechecked calls elisacoreCloneObjectPartitionPrechecked.
func CloneObjectPartitionPrechecked(module ModuleRef, int Int, int2 Int, char *Char, longLong *LongLong, size Size) ModuleRef {
	return C.elisacoreCloneObjectPartitionPrechecked(module, int, int2, char, longLong, size)
}
