//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Analysis.h>
#include <llvm-c/BitWriter.h>
#include <llvm-c/Core.h>
#include <llvm-c/TargetMachine.h>
#include "parallel_emit.h"

extern void elisacorePruneObjectDeclarations(LLVMModuleRef m);
*/
import "C"

// ContextSetDiscardValueNames calls LLVMContextSetDiscardValueNames.
func ContextSetDiscardValueNames(context ContextRef, discard Bool) {
	C.LLVMContextSetDiscardValueNames(context, discard)
}

// IsDeclaration calls LLVMIsDeclaration.
func IsDeclaration(global ValueRef) Bool {
	return C.LLVMIsDeclaration(global)
}

// WeakODRLinkage is C's LLVMWeakODRLinkage.
const WeakODRLinkage = C.LLVMWeakODRLinkage
