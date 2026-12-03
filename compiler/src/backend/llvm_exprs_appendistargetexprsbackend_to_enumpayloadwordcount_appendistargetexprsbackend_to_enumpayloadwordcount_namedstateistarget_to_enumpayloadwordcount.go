//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) namedStateIsTarget(expr ast.Expr) (*semantic.StructType, []string, bool) {
	if paren, ok := expr.(*ast.ParenExpr); ok && paren != nil {
		return s.namedStateIsTarget(paren.Inner)
	}
	typedExpr, ok := expr.(*ast.TypeExprExpr)
	if !ok || typedExpr == nil || typedExpr.Type == nil {
		return nil, nil, false
	}
	switch n := typedExpr.Type.(type) {
	case *ast.NamedType:
		base, ok := s.g.lookupNamedType(n.Name)
		if !ok {
			return nil, nil, false
		}
		structType, ok := base.(*semantic.StructType)
		if !ok || structType == nil || len(structType.NamedStateCases) == 0 {
			return nil, nil, false
		}
		return structType, append([]string(nil), structType.NamedStateCases...), true
	case *ast.GenericType:
		base, ok := s.g.lookupNamedType(n.Name)
		if !ok {
			return nil, nil, false
		}
		structType, ok := base.(*semantic.StructType)
		if !ok || structType == nil || len(structType.NamedStateCases) == 0 {
			return nil, nil, false
		}
		params := structGenericParams(structType)
		if len(n.Args) != len(params) {
			return nil, nil, false
		}
		for i, param := range params {
			if param.Kind != ast.GenericParamState {
				continue
			}
			cases, ok := namedStateCasesFromTypeExpr(n.Args[i])
			if !ok {
				return nil, nil, false
			}
			return structType, cases, true
		}
		return nil, nil, false
	default:
		return nil, nil, false
	}
}
func namedStateCasesFromTypeExpr(expr ast.TypeExpr) ([]string, bool) {
	switch n := expr.(type) {
	case *ast.NamedType:
		return []string{n.Name}, true
	case *ast.StateSetTypeExpr:
		return append([]string(nil), n.Cases...), true
	default:
		return nil, false
	}
}
func derivedStateSelfFieldPath(expr ast.Expr) ([]string, bool) {
	switch n := expr.(type) {
	case *ast.Ident:
		if n.Name == "self" {
			return nil, true
		}
		return nil, false
	case *ast.FieldExpr:
		path, ok := derivedStateSelfFieldPath(n.Object)
		if !ok {
			return nil, false
		}
		return append(path, n.Field), true
	case *ast.ParenExpr:
		return derivedStateSelfFieldPath(n.Inner)
	default:
		return nil, false
	}
}
func (s *functionState) emitEnumCompareExpr(op lexer.TokenKind, enumType *semantic.EnumType, left llvm.ValueRef, right llvm.ValueRef, resultType semantic.Type) (llvm.ValueRef, semantic.Type, error) {
	if enumType == nil {
		return nil, nil, fmt.Errorf("missing enum type for comparison")
	}
	if enumType.Packed {
		pred := llvm.IntPredicate(llvm.IntEQ)
		if op == lexer.TOKEN_BANGEQ {
			pred = llvm.IntPredicate(llvm.IntNE)
		}
		return llvm.BuildICmp(s.builder, pred, left, right, cStringFree("enumcmp.packed")), resultType, nil
	}
	if enumIsTagOnly(enumType) {
		pred := llvm.IntPredicate(llvm.IntEQ)
		if op == lexer.TOKEN_BANGEQ {
			pred = llvm.IntPredicate(llvm.IntNE)
		}
		return llvm.BuildICmp(s.builder, pred, left, right, cStringFree("enumcmp.tagonly")), resultType, nil
	}
	leftTag := llvm.BuildExtractValue(s.builder, left, 0, cStringFree("enumcmp.left.tag"))
	rightTag := llvm.BuildExtractValue(s.builder, right, 0, cStringFree("enumcmp.right.tag"))
	equal := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftTag, rightTag, cStringFree("enumcmp.tag.eq"))

	payloadSlots, err := s.enumPayloadWordCount(enumType)
	if err != nil {
		return nil, nil, err
	}
	if payloadSlots > 0 {
		leftPayload := llvm.BuildExtractValue(s.builder, left, 1, cStringFree("enumcmp.left.payload"))
		rightPayload := llvm.BuildExtractValue(s.builder, right, 1, cStringFree("enumcmp.right.payload"))
		for i := uint64(0); i < payloadSlots; i++ {
			nameSuffix := fmt.Sprintf(".%d", i)
			leftWord := llvm.BuildExtractValue(s.builder, leftPayload, llvm.Unsigned(i), cStringFree("enumcmp.left.word"+nameSuffix))
			rightWord := llvm.BuildExtractValue(s.builder, rightPayload, llvm.Unsigned(i), cStringFree("enumcmp.right.word"+nameSuffix))
			wordEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftWord, rightWord, cStringFree("enumcmp.word.eq"+nameSuffix))
			equal = llvm.BuildAnd(s.builder, equal, wordEqual, cStringFree("enumcmp.and"+nameSuffix))
		}
	}
	if op == lexer.TOKEN_BANGEQ {
		return llvm.BuildNot(s.builder, equal, cStringFree("enumcmp.ne")), resultType, nil
	}
	return equal, resultType, nil
}
func (s *functionState) encodePackedEnumHandle(rowPtr llvm.ValueRef, enumType *semantic.EnumType) (llvm.ValueRef, error) {
	return s.encodePackedEnumHandleWithStore(rowPtr, enumType, nil)
}
func (s *functionState) encodePackedEnumHandleWithStore(rowPtr llvm.ValueRef, enumType *semantic.EnumType, storeValue llvm.ValueRef) (llvm.ValueRef, error) {
	if enumType == nil || !enumType.Packed {
		return nil, fmt.Errorf("missing packed enum handle metadata")
	}
	storeType := enumType.StoreType
	if storeType == nil {
		return nil, fmt.Errorf("packed enum %s is missing store metadata", enumType.Name)
	}
	if storeValue == nil {
		return nil, fmt.Errorf("packed enum %s encode requires store context", enumType.Name)
	}
	return (&packedStoreOps{s: s, storeValue: storeValue, storeType: storeType}).encodeHandle(rowPtr, enumType, "packed.encode.store")
}
func (s *functionState) decodePackedEnumHandle(handleValue llvm.ValueRef, enumType *semantic.EnumType) (llvm.ValueRef, error) {
	return s.decodePackedEnumHandleWithStore(handleValue, enumType, nil)
}
func (s *functionState) decodePackedEnumHandleWithStore(handleValue llvm.ValueRef, enumType *semantic.EnumType, store *packedStoreBinding) (llvm.ValueRef, error) {
	if enumType == nil || !enumType.Packed {
		return nil, fmt.Errorf("missing packed enum handle metadata")
	}
	ops, ok := s.packedStoreOpsFromBinding(store)
	if !ok {
		return nil, fmt.Errorf("packed enum %s decode requires store context", enumType.Name)
	}
	return ops.decodeHandle(handleValue, enumType, "packed.decode.store")
}
func (s *functionState) enumPayloadWordCount(enumType *semantic.EnumType) (uint64, error) {
	if enumType == nil {
		return 0, nil
	}
	maxSlots := uint64(0)
	for _, variant := range enumType.Variants {
		slots, err := s.g.enumVariantPayloadSlots(enumType, variant)
		if err != nil {
			return 0, err
		}
		if slots > maxSlots {
			maxSlots = slots
		}
	}
	return maxSlots, nil
}
