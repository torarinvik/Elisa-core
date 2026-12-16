//go:build cgo

package llvm

/*
#include <llvm-c/Core.h>
*/
import "C"

// IsIntrinsic reports whether function is an LLVM intrinsic, which has no address.
func IsIntrinsic(function ValueRef) bool { return C.LLVMGetIntrinsicID(function) != 0 }

// CallPassesArgument reports whether value is an argument of call.
func CallPassesArgument(call, value ValueRef) bool {
	for i := C.unsigned(0); i < C.LLVMGetNumArgOperands(call); i++ {
		if C.LLVMGetOperand(call, i) == value {
			return true
		}
	}
	return false
}

// SetCalledValue makes call call function. The callee is a call's last operand.
func SetCalledValue(call, function ValueRef) {
	C.LLVMSetOperand(call, C.unsigned(C.LLVMGetNumOperands(call)-1), function)
}

func ReplaceAllUsesWith(value, replacement ValueRef) {
	C.LLVMReplaceAllUsesWith(value, replacement)
}

// SetMustTailCall requires call to be lowered as a jump. In a variadic function it
// passes on every argument the function received.
func SetMustTailCall(call ValueRef) {
	C.LLVMSetTailCallKind(call, C.LLVMTailCallKindMustTail)
}
