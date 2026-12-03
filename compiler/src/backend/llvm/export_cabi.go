package llvm

/*
#include <stdlib.h>
#include <llvm-c/Core.h>
#include <llvm-c/Target.h>
*/
import "C"

// OffsetOfElement calls LLVMOffsetOfElement.
func OffsetOfElement(td TargetDataRef, structTy TypeRef, element Unsigned) UnsignedLongLong {
	return C.LLVMOffsetOfElement(td, structTy, element)
}

// ArrayTypeKind is C's LLVMArrayTypeKind.
const ArrayTypeKind = C.LLVMArrayTypeKind

// GetElementType calls LLVMGetElementType.
func GetElementType(typ TypeRef) TypeRef {
	return C.LLVMGetElementType(typ)
}

// GetArrayLength2 calls LLVMGetArrayLength2.
func GetArrayLength2(arrayTy TypeRef) Uint64 {
	return C.LLVMGetArrayLength2(arrayTy)
}

// FloatTypeKind is C's LLVMFloatTypeKind.
const FloatTypeKind = C.LLVMFloatTypeKind

// DoubleTypeKind is C's LLVMDoubleTypeKind.
const DoubleTypeKind = C.LLVMDoubleTypeKind

// VectorType calls LLVMVectorType.
func VectorType(elementType TypeRef, elementCount Unsigned) TypeRef {
	return C.LLVMVectorType(elementType, elementCount)
}
