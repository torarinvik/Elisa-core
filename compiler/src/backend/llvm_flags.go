//go:build cgo

package backend

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

func (s *functionState) emitFlagsIndexExpr(expr *ast.IndexExpr, flagType *semantic.ConstEnumType) (llvm.ValueRef, semantic.Type, error) {
	if expr == nil || flagType == nil {
		return nil, nil, fmt.Errorf("missing flags index metadata")
	}
	flagsValue, flagsType, err := s.emitExpr(expr.Object, nil)
	if err != nil {
		return nil, nil, err
	}
	flagsType = semantic.StripAggregateStateType(flagsType)
	if ref, ok := flagsType.(*semantic.RefType); ok && ref != nil {
		loaded, err := s.loadValue(flagsValue, ref.Elem, "flags")
		if err != nil {
			return nil, nil, err
		}
		flagsValue = loaded
		flagsType = semantic.StripAggregateStateType(ref.Elem)
	}
	if _, ok := semantic.FlagsInstanceType(flagsType); !ok {
		return nil, nil, fmt.Errorf("flags membership indexing requires Flags[T], got %s", flagsType)
	}
	bitsValue := llvm.BuildExtractValue(s.builder, flagsValue, 0, cStringFree("flags.bits"))
	indexValue, indexType, err := s.emitExpr(expr.Index, flagType)
	if err != nil {
		return nil, nil, err
	}
	u64Type := s.g.namedType("u64")
	indexValue, err = s.coerceValue(indexValue, indexType, u64Type)
	if err != nil {
		return nil, nil, err
	}
	u64LLVMType, err := s.g.lowerType(u64Type)
	if err != nil {
		return nil, nil, err
	}
	one := llvm.ConstInt(u64LLVMType, 1, 0)
	zero := llvm.ConstInt(u64LLVMType, 0, 0)
	maskValue := llvm.BuildShl(s.builder, one, indexValue, cStringFree("flags.mask"))
	hitValue := llvm.BuildAnd(s.builder, bitsValue, maskValue, cStringFree("flags.hit"))
	boolValue := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), hitValue, zero, cStringFree("flags.has"))
	return boolValue, s.g.namedType("bool"), nil
}
