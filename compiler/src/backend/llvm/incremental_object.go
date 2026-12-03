//go:build cgo

package llvm

/*
#cgo darwin,arm64 CXXFLAGS: -std=c++17 -I/opt/homebrew/opt/llvm/include
#cgo darwin,amd64 CXXFLAGS: -std=c++17 -I/usr/local/opt/llvm/include
#cgo linux CXXFLAGS: -std=c++17 -I/usr/lib/llvm-23/include -I/usr/include -I/usr/lib/llvm-22/include -I/usr/lib/llvm-21/include -I/usr/lib/llvm-20/include -I/usr/lib/llvm-19/include -I/usr/lib/llvm-18/include -I/usr/lib/llvm-17/include -I/usr/lib/llvm-16/include -I/usr/lib/llvm-15/include
#cgo windows,amd64 CXXFLAGS: -std=c++17 -IC:/msys64/mingw64/include
#cgo windows,arm64 CXXFLAGS: -std=c++17 -IC:/msys64/clangarm64/include
#include <stdlib.h>
#include <llvm-c/BitWriter.h>
#include <llvm-c/Core.h>
#include <llvm-c/TargetMachine.h>
#include "parallel_emit.h"
*/
import "C"

func CBool(b bool) Int {
	if b {
		return 1
	}
	return 0
}

// ObjectPartitionWeight calls elisacoreObjectPartitionWeight.
func ObjectPartitionWeight(module ModuleRef) LongLong {
	return C.elisacoreObjectPartitionWeight(module)
}

// SelectiveCloneSupported calls elisacoreSelectiveCloneSupported.
func SelectiveCloneSupported(module ModuleRef) Int {
	return C.elisacoreSelectiveCloneSupported(module)
}

// GetTargetMachineTriple calls LLVMGetTargetMachineTriple.
func GetTargetMachineTriple(target TargetMachineRef) *Char {
	return C.LLVMGetTargetMachineTriple(target)
}

// GetTargetMachineCPU calls LLVMGetTargetMachineCPU.
func GetTargetMachineCPU(target TargetMachineRef) *Char {
	return C.LLVMGetTargetMachineCPU(target)
}

// GetTargetMachineFeatureString calls LLVMGetTargetMachineFeatureString.
func GetTargetMachineFeatureString(target TargetMachineRef) *Char {
	return C.LLVMGetTargetMachineFeatureString(target)
}

// StableObjectOwners calls elisacoreStableObjectOwners.
func StableObjectOwners(module ModuleRef, int Int, size *Size) *LongLong {
	return C.elisacoreStableObjectOwners(module, int, size)
}

// UnsignedChar is C's uchar.
type UnsignedChar = C.uchar

// ObjectImportSets calls elisacoreObjectImportSets.
func ObjectImportSets(module ModuleRef, longLong *LongLong, size Size, int Int, longLong2 LongLong) *UnsignedChar {
	return C.elisacoreObjectImportSets(module, longLong, size, int, longLong2)
}

// WriteBitcodeToMemoryBuffer calls LLVMWriteBitcodeToMemoryBuffer.
func WriteBitcodeToMemoryBuffer(module ModuleRef) MemoryBufferRef {
	return C.LLVMWriteBitcodeToMemoryBuffer(module)
}

// DisposeMemoryBuffer calls LLVMDisposeMemoryBuffer.
func DisposeMemoryBuffer(memoryBuffer MemoryBufferRef) {
	C.LLVMDisposeMemoryBuffer(memoryBuffer)
}

// GetBufferStart calls LLVMGetBufferStart.
func GetBufferStart(memoryBuffer MemoryBufferRef) *Char {
	return C.LLVMGetBufferStart(memoryBuffer)
}

// GetBufferSize calls LLVMGetBufferSize.
func GetBufferSize(memoryBuffer MemoryBufferRef) Size {
	return C.LLVMGetBufferSize(memoryBuffer)
}

// LoadObjectPartitionImporting calls elisacoreLoadObjectPartitionImporting.
func LoadObjectPartitionImporting(context ContextRef, char *Char, size Size, int Int, int2 Int, char2 *Char, longLong *LongLong, size2 Size, unsignedChar *UnsignedChar, char3 **Char) ModuleRef {
	return C.elisacoreLoadObjectPartitionImporting(context, char, size, int, int2, char2, longLong, size2, unsignedChar, char3)
}

// EmitPartitionObject calls elisacoreEmitPartitionObject.
func EmitPartitionObject(module ModuleRef, char *Char, char2 *Char, char3 *Char, int Int, memoryBuffer *MemoryBufferRef, char4 **Char) Int {
	return C.elisacoreEmitPartitionObject(module, char, char2, char3, int, memoryBuffer, char4)
}
