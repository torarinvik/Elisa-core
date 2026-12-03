//go:build cgo

package llvm

/*
#include <llvm-c/Core.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>

#if defined(__unix__) || defined(__APPLE__)
#include <pthread.h>

enum {
	elisaPthreadMutexSize = sizeof(pthread_mutex_t),
	elisaPthreadMutexAlign = _Alignof(pthread_mutex_t),
	elisaPthreadCondSize = sizeof(pthread_cond_t),
	elisaPthreadCondAlign = _Alignof(pthread_cond_t),
	elisaPthreadOnceSize = sizeof(pthread_once_t),
	elisaPthreadOnceAlign = _Alignof(pthread_once_t),
};
#else
enum {
	elisaPthreadMutexSize = 0, elisaPthreadMutexAlign = 0,
	elisaPthreadCondSize = 0, elisaPthreadCondAlign = 0,
	elisaPthreadOnceSize = 0, elisaPthreadOnceAlign = 0,
};
#endif
*/
import "C"

// PthreadMutexSize is C's elisaPthreadMutexSize.
const PthreadMutexSize = C.elisaPthreadMutexSize

// PthreadMutexAlign is C's elisaPthreadMutexAlign.
const PthreadMutexAlign = C.elisaPthreadMutexAlign

// PthreadCondSize is C's elisaPthreadCondSize.
const PthreadCondSize = C.elisaPthreadCondSize

// PthreadCondAlign is C's elisaPthreadCondAlign.
const PthreadCondAlign = C.elisaPthreadCondAlign

// PthreadOnceSize is C's elisaPthreadOnceSize.
const PthreadOnceSize = C.elisaPthreadOnceSize

// PthreadOnceAlign is C's elisaPthreadOnceAlign.
const PthreadOnceAlign = C.elisaPthreadOnceAlign

// GetDefaultTargetTriple calls LLVMGetDefaultTargetTriple.
func GetDefaultTargetTriple() *Char {
	return C.LLVMGetDefaultTargetTriple()
}

// ABIAlignmentOfType calls LLVMABIAlignmentOfType.
func ABIAlignmentOfType(td TargetDataRef, typ TypeRef) Unsigned {
	return C.LLVMABIAlignmentOfType(td, typ)
}
