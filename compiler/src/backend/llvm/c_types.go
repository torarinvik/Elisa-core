package llvm

/*
#include <stddef.h>
#include <stdint.h>
#include <llvm-c/Core.h>
#include <llvm-c/DebugInfo.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>
#include <llvm-c/Error.h>
#include <llvm-c/Analysis.h>
#include <llvm-c/Transforms/PassBuilder.h>
*/
import "C"

// AtomicOrdering is C's LLVMAtomicOrdering.
type AtomicOrdering = C.LLVMAtomicOrdering

// AtomicRMWBinOp is C's LLVMAtomicRMWBinOp.
type AtomicRMWBinOp = C.LLVMAtomicRMWBinOp

// AttributeIndex is C's LLVMAttributeIndex.
type AttributeIndex = C.LLVMAttributeIndex

// AttributeRef is C's LLVMAttributeRef.
type AttributeRef = C.LLVMAttributeRef

// CodeGenFileType is C's LLVMCodeGenFileType.
type CodeGenFileType = C.LLVMCodeGenFileType

// ErrorRef is C's LLVMErrorRef.
type ErrorRef = C.LLVMErrorRef

// MemoryBufferRef is C's LLVMMemoryBufferRef.
type MemoryBufferRef = C.LLVMMemoryBufferRef

// PassBuilderOptionsRef is C's LLVMPassBuilderOptionsRef.
type PassBuilderOptionsRef = C.LLVMPassBuilderOptionsRef

// VerifierFailureAction is C's LLVMVerifierFailureAction.
type VerifierFailureAction = C.LLVMVerifierFailureAction

// Int64 is C's int64 t.
type Int64 = C.int64_t

// LongLong is C's longlong.
type LongLong = C.longlong
