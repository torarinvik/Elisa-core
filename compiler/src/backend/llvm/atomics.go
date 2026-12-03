//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Core.h>
*/
import "C"

func BackendAtomicOrderingSeqCst() AtomicOrdering {
	return C.LLVMAtomicOrderingSequentiallyConsistent
}

func BackendAtomicRMWOp(name string) AtomicRMWBinOp {
	switch name {
	case "fetch_add":
		return C.LLVMAtomicRMWBinOpAdd
	case "fetch_sub":
		return C.LLVMAtomicRMWBinOpSub
	case "fetch_or":
		return C.LLVMAtomicRMWBinOpOr
	case "fetch_and":
		return C.LLVMAtomicRMWBinOpAnd
	case "fetch_xor":
		return C.LLVMAtomicRMWBinOpXor
	default:
		return C.LLVMAtomicRMWBinOpXchg
	}
}

// BuildFence calls LLVMBuildFence.
func BuildFence(builder BuilderRef, ordering AtomicOrdering, singleThread Bool, name *Char) ValueRef {
	return C.LLVMBuildFence(builder, ordering, singleThread, name)
}

// SetOrdering calls LLVMSetOrdering.
func SetOrdering(memoryAccessInst ValueRef, ordering AtomicOrdering) {
	C.LLVMSetOrdering(memoryAccessInst, ordering)
}

// BuildAtomicRMW calls LLVMBuildAtomicRMW.
func BuildAtomicRMW(builder BuilderRef, op AtomicRMWBinOp, pointer ValueRef, value ValueRef, ordering AtomicOrdering, singleThread Bool) ValueRef {
	return C.LLVMBuildAtomicRMW(builder, op, pointer, value, ordering, singleThread)
}

// AtomicRMWBinOpXchg is C's LLVMAtomicRMWBinOpXchg.
const AtomicRMWBinOpXchg = C.LLVMAtomicRMWBinOpXchg

// BuildAtomicCmpXchg calls LLVMBuildAtomicCmpXchg.
func BuildAtomicCmpXchg(builder BuilderRef, pointer ValueRef, cmp ValueRef, new ValueRef, successOrdering AtomicOrdering, failureOrdering AtomicOrdering, singleThread Bool) ValueRef {
	return C.LLVMBuildAtomicCmpXchg(builder, pointer, cmp, new, successOrdering, failureOrdering, singleThread)
}

// AtomicOrderingMonotonic is C's LLVMAtomicOrderingMonotonic.
const AtomicOrderingMonotonic = C.LLVMAtomicOrderingMonotonic

// AtomicOrderingAcquire is C's LLVMAtomicOrderingAcquire.
const AtomicOrderingAcquire = C.LLVMAtomicOrderingAcquire

// AtomicOrderingSequentiallyConsistent is C's LLVMAtomicOrderingSequentiallyConsistent.
const AtomicOrderingSequentiallyConsistent = C.LLVMAtomicOrderingSequentiallyConsistent

// AtomicOrderingRelease is C's LLVMAtomicOrderingRelease.
const AtomicOrderingRelease = C.LLVMAtomicOrderingRelease

// AtomicOrderingAcquireRelease is C's LLVMAtomicOrderingAcquireRelease.
const AtomicOrderingAcquireRelease = C.LLVMAtomicOrderingAcquireRelease
