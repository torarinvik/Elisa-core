//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// emitFixedArrayLengthExpr lowers `.count` and `.len` on a fixed-size array `T[N]`, or on a
// reference to one, to the constant N. The analyzer types both fields as usize
// (lookupFieldWithDiagnostics); a fixed-size array keeps no length at run time, so nothing is
// read from it. An object that is not a plain path, such as a call, is still evaluated for
// what it does. A fold comprehension over a fixed-size array reads its source's `.count`
// (parserdesugar.BuildPinnedFoldReduce), so the fold depends on this too.
func (s *functionState) emitFixedArrayLengthExpr(expr *ast.FieldExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil || (expr.Field != "count" && expr.Field != "len") {
		return nil, nil, false, nil
	}
	objectType := s.exprType(expr.Object)
	if ref, ok := objectType.(*semantic.RefType); ok && ref != nil {
		objectType = ref.Elem
	}
	arrayType, ok := semantic.StripAggregateStateType(objectType).(*semantic.ArrayType)
	if !ok || arrayType == nil {
		return nil, nil, false, nil
	}
	length, ok := s.fixedArrayLength(arrayType)
	if !ok {
		return nil, nil, true, fmt.Errorf("%s of %s needs a compile-time array length", expr.Field, arrayType.String())
	}
	if !isPlainFieldPath(expr) {
		if _, _, err := s.emitExpr(expr.Object, nil); err != nil {
			return nil, nil, true, err
		}
	}
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	return llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(length), 0), usizeType, true, nil
}

// fixedArrayLength is the element count of a fixed-size array: its written length, or the
// value its length parameter is bound to in the function being emitted.
func (s *functionState) fixedArrayLength(arrayType *semantic.ArrayType) (int64, bool) {
	if arrayType.HasConstSize && arrayType.ConstSize >= 0 {
		return arrayType.ConstSize, true
	}
	if arrayType.ConstParam == "" {
		return 0, false
	}
	bound, ok := s.typeMap[arrayType.ConstParam].(*semantic.ConstValueType)
	if !ok || bound == nil || bound.Value.Kind != semantic.ConstInt || bound.Value.Int < 0 {
		return 0, false
	}
	return bound.Value.Int, true
}
