//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitStructMatchFieldValue(actualValue llvm.ValueRef, actualType semantic.Type, field structLiteralField, name string) (llvm.ValueRef, error) {
	return llvm.BuildExtractValue(s.builder, actualValue, llvm.Unsigned(field.Index), cStringFree(name)), nil
}

// emitRangeMatchPatternTest emits the docs/122 §5.2 range arm (`LO..<HI` / `LO..=HI`):
// scrutinee >= LO chained through an intermediate block into scrutinee </<= HI, with
// signedness taken from the common comparison type — the two-comparison analogue of
// emitLiteralMatchPatternTest's single equality.
func (s *functionState) emitRangeMatchPatternTest(p *ast.MatchRangePattern, actualValue llvm.ValueRef, actualType semantic.Type, successBB llvm.BlockRef, failureBB llvm.BlockRef) error {
	if p.Lo == nil || p.Hi == nil {
		return fmt.Errorf("range pattern is missing a bound")
	}
	actualType = semantic.StripAggregateStateType(actualType)
	comparisonType := actualType
	for _, bound := range []ast.Expr{p.Lo, p.Hi} {
		boundType := s.exprType(bound)
		if semantic.IsNumericType(comparisonType) && semantic.IsNumericType(boundType) {
			comparisonType = semantic.CommonNumericType(comparisonType, boundType)
		}
	}
	if isFloatType(comparisonType) {
		return fmt.Errorf("range patterns require an integer or char scrutinee")
	}
	coercedActual := actualValue
	if comparisonType != actualType {
		var err error
		coercedActual, err = s.coerceValue(actualValue, actualType, comparisonType)
		if err != nil {
			return err
		}
	}
	signed := isSignedIntegerType(comparisonType)
	gePred := llvm.IntPredicate(llvm.IntUGE)
	hiPred := llvm.IntPredicate(llvm.IntULT)
	if p.Inclusive {
		hiPred = llvm.IntPredicate(llvm.IntULE)
	}
	if signed {
		gePred = llvm.IntPredicate(llvm.IntSGE)
		hiPred = llvm.IntPredicate(llvm.IntSLT)
		if p.Inclusive {
			hiPred = llvm.IntPredicate(llvm.IntSLE)
		}
	}
	loValue, _, err := s.emitExpr(p.Lo, comparisonType)
	if err != nil {
		return err
	}
	hiBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.range.hi"))
	loCmp := llvm.BuildICmp(s.builder, gePred, coercedActual, loValue, cStringFree("match.range.lo"))
	llvm.BuildCondBr(s.builder, loCmp, hiBB, failureBB)
	llvm.PositionBuilderAtEnd(s.builder, hiBB)
	hiValue, _, err := s.emitExpr(p.Hi, comparisonType)
	if err != nil {
		return err
	}
	hiCmp := llvm.BuildICmp(s.builder, hiPred, coercedActual, hiValue, cStringFree("match.range.hi.cmp"))
	llvm.BuildCondBr(s.builder, hiCmp, successBB, failureBB)
	return nil
}

func (s *functionState) emitLiteralMatchPatternTest(literalExpr ast.Expr, actualValue llvm.ValueRef, actualType semantic.Type, successBB llvm.BlockRef, failureBB llvm.BlockRef) error {
	if literalExpr == nil {
		return fmt.Errorf("missing literal pattern expression")
	}
	actualType = semantic.StripAggregateStateType(actualType)
	if optionalType, ok := actualType.(*semantic.OptionalType); ok {
		return s.emitOptionalLiteralPatternTest(literalExpr, actualValue, optionalType, successBB, failureBB)
	}
	literalType := s.exprType(literalExpr)
	if optionalLiteral, ok := literalType.(*semantic.OptionalType); ok {
		literalType = optionalLiteral.Value
	}
	// A string pattern nested inside a tuple/payload position is a parser/backend-synthesized
	// StringLit with no analyzer type-table entry; without a type it would fall through to the
	// scalar icmp below and compare the view AGGREGATE (invalid IR). Compare it as the
	// scrutinee field's own string-carrier kind instead.
	if literalType == nil {
		if _, isStr := literalExpr.(*ast.StringLit); isStr && classifyRuntimeStringCompareKind(actualType) != runtimeStringCompareNone {
			literalType = actualType
		}
	}
	if literalText, ok := s.staticCStringLiteral(literalExpr); ok && classifyRuntimeStringCompareKind(actualType) == runtimeStringCompareView {
		// `actualValue` is the scrutinee already evaluated by the match lowering.
		// Reusing it preserves exactly-once evaluation while applying the same
		// length/null-guarded tiny-literal path used by view equality.
		if _, isStringLiteral := literalExpr.(*ast.StringLit); isStringLiteral {
			viewType := actualType
			if ref, isReference := actualType.(*semantic.RefType); isReference {
				if _, isView := ref.Elem.(*semantic.SViewType); isView {
					viewType = ref.Elem
					var err error
					actualValue, err = s.loadValue(actualValue, viewType, "match.sview")
					if err != nil {
						return err
					}
				} else {
					viewType = nil
				}
			}
			if viewType != nil {
				cmp, err := s.emitStringViewValueStaticLiteralEqual(actualValue, literalExpr, literalText)
				if err != nil {
					return err
				}
				llvm.BuildCondBr(s.builder, cmp, successBB, failureBB)
				return nil
			}
		}
	}
	if helperName, firstType, secondType, swap, ok := runtimeStringCompareInfo(actualType, literalType); ok {
		cmp, err := s.emitRuntimeStringCompareLiteralValue(actualValue, literalExpr, literalType, helperName, firstType, secondType, swap)
		if err != nil {
			return err
		}
		llvm.BuildCondBr(s.builder, cmp, successBB, failureBB)
		return nil
	}
	comparisonType := actualType
	if semantic.IsNumericType(actualType) && semantic.IsNumericType(literalType) {
		comparisonType = semantic.CommonNumericType(actualType, literalType)
	}
	coercedActual := actualValue
	if comparisonType != actualType {
		var err error
		coercedActual, err = s.coerceValue(actualValue, actualType, comparisonType)
		if err != nil {
			return err
		}
	}
	literalValue, _, err := s.emitExpr(literalExpr, comparisonType)
	if err != nil {
		return err
	}
	if isFloatType(comparisonType) {
		cmp := llvm.BuildFCmp(s.builder, llvm.RealOEQ, coercedActual, literalValue, cStringFree("match.literal.eq"))
		llvm.BuildCondBr(s.builder, cmp, successBB, failureBB)
		return nil
	}
	cmp := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), coercedActual, literalValue, cStringFree("match.literal.eq"))
	llvm.BuildCondBr(s.builder, cmp, successBB, failureBB)
	return nil
}

// emitOptionalLiteralPatternTest tests an optional field against a literal: `null` fits an
// absent value, and any other literal a value that is present and equal to it.
func (s *functionState) emitOptionalLiteralPatternTest(literalExpr ast.Expr, actualValue llvm.ValueRef, optionalType *semantic.OptionalType, successBB llvm.BlockRef, failureBB llvm.BlockRef) error {
	presentValue, err := s.extractOptionalPresent(actualValue, optionalType)
	if err != nil {
		return err
	}
	if _, isNull := literalExpr.(*ast.NullLit); isNull {
		llvm.BuildCondBr(s.builder, presentValue, failureBB, successBB)
		return nil
	}
	payloadBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.literal.present"))
	llvm.BuildCondBr(s.builder, presentValue, payloadBB, failureBB)
	llvm.PositionBuilderAtEnd(s.builder, payloadBB)
	payloadValue, err := s.extractOptionalPayload(actualValue, optionalType)
	if err != nil {
		return err
	}
	return s.emitLiteralMatchPatternTest(literalExpr, payloadValue, optionalType.Value, successBB, failureBB)
}

func (s *functionState) emitRuntimeStringCompareLiteralValue(actualValue llvm.ValueRef, literalExpr ast.Expr, literalType semantic.Type, helperName string, firstType semantic.Type, secondType semantic.Type, swap bool) (llvm.ValueRef, error) {
	firstValue := actualValue
	secondValue, _, err := s.emitExpr(literalExpr, literalType)
	if err != nil {
		return nil, err
	}
	if swap {
		firstValue, secondValue = secondValue, firstValue
	}
	helperReturn := s.g.namedType("int")
	helperType := &semantic.FuncType{Name: helperName, Params: []semantic.Type{firstType, secondType}, Return: helperReturn}
	callee, err := s.g.ensureFunctionDeclared(helperName, helperType)
	if err != nil {
		return nil, err
	}
	llvmFnType, err := s.g.lowerFunctionType(helperType)
	if err != nil {
		return nil, err
	}
	call := s.buildCall(llvmFnType, callee, []llvm.ValueRef{firstValue, secondValue}, "match.literal.str")
	helperLLVMType, err := s.g.lowerType(helperReturn)
	if err != nil {
		return nil, err
	}
	zero := llvm.ConstInt(helperLLVMType, 0, 0)
	return llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), call, zero, cStringFree("match.literal.str.eq")), nil
}
func (s *functionState) emitMatchedVariantPayloadPatternTest(pattern *ast.MatchVariantPattern, actualValue llvm.ValueRef, decodedActualValue llvm.ValueRef, enumType *semantic.EnumType, variant *semantic.EnumVariant, store *packedStoreBinding, originExpr ast.Expr, successBB llvm.BlockRef, failureBB llvm.BlockRef) (llvm.ValueRef, packedPayloadValueCache, error) {
	matchedDecodedValue := decodedActualValue
	if pattern == nil || variant == nil {
		llvm.BuildBr(s.builder, successBB)
		return matchedDecodedValue, packedPayloadValueCache{}, nil
	}
	if len(pattern.Args) == 0 {
		llvm.BuildBr(s.builder, successBB)
		return matchedDecodedValue, packedPayloadValueCache{}, nil
	}
	namedCount := 0
	for i := range pattern.Args {
		if pattern.Args[i].Name != "" {
			namedCount++
		}
	}
	var orderedArgs []*ast.MatchPatternArg
	if namedCount == 0 {
		if len(pattern.Args) != len(variant.Payload) {
			return nil, packedPayloadValueCache{}, fmt.Errorf("match arm %s.%s expects %d payload patterns, got %d", pattern.EnumName, pattern.Variant, len(variant.Payload), len(pattern.Args))
		}
		orderedArgs = make([]*ast.MatchPatternArg, len(pattern.Args))
		for i := range pattern.Args {
			orderedArgs[i] = &pattern.Args[i]
		}
	} else {
		if namedCount != len(pattern.Args) {
			return nil, packedPayloadValueCache{}, fmt.Errorf("match arm %s.%s cannot mix positional and named payload patterns", pattern.EnumName, pattern.Variant)
		}
		var err error
		orderedArgs, err = s.resolveMatchPatternArgs(pattern, variant)
		if err != nil {
			return nil, packedPayloadValueCache{}, err
		}
	}
	lastNestedPattern := -1
	for i := range orderedArgs {
		if orderedArgs[i] != nil && orderedArgs[i].Pattern != nil {
			lastNestedPattern = i
		}
	}
	if lastNestedPattern < 0 {
		llvm.BuildBr(s.builder, successBB)
		return matchedDecodedValue, packedPayloadValueCache{}, nil
	}
	payloadValues, err := s.extractEnumVariantPayloadValues(actualValue, matchedDecodedValue, enumType, variant, store, originExpr)
	if err != nil {
		return nil, packedPayloadValueCache{}, err
	}
	var cachedPayloads packedPayloadValueCache
	for i, value := range payloadValues {
		if value == nil {
			continue
		}
		cachedPayloads.add(variant.PayloadLabel(i), value)
	}
	for i := range orderedArgs {
		arg := orderedArgs[i]
		if arg == nil || arg.Pattern == nil {
			continue
		}
		nextSuccess := successBB
		if i != lastNestedPattern {
			nextSuccess = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.pattern.next"))
		}
		if _, _, err := s.emitMatchPatternTest(arg.Pattern, payloadValues[i], nil, variant.Payload[i], s.nestedPayloadPatternStore(variant.Payload[i], enumType, store), nil, nil, nextSuccess, failureBB); err != nil {
			return nil, packedPayloadValueCache{}, err
		}
		if i != lastNestedPattern {
			llvm.PositionBuilderAtEnd(s.builder, nextSuccess)
		}
	}
	return matchedDecodedValue, cachedPayloads, nil
}

// nestedPayloadPatternStore picks the store binding to thread into a NESTED payload pattern.
// Stores are per hierarchy ROOT (docs/77): the outer scrutinee's store is only meaningful for a
// payload field handle of the SAME root. A payload of a different packed hierarchy (`Decl.TypeDecl`
// carrying a `Type` handle) must NOT inherit the outer store — reading the inner handle's tag
// against the wrong store yields garbage and a silent false mismatch. Passing nil instead lets the
// nested MatchVariantPattern case resolve the field enum's own store via lookupPackedStore.
func (s *functionState) nestedPayloadPatternStore(fieldType semantic.Type, outerEnum *semantic.EnumType, store *packedStoreBinding) *packedStoreBinding {
	if store == nil {
		return nil
	}
	fieldEnum, ok := semantic.StripAggregateStateType(fieldType).(*semantic.EnumType)
	if !ok || fieldEnum == nil || !fieldEnum.Packed {
		return store
	}
	if outerEnum != nil && fieldEnum.Root() == outerEnum.Root() {
		return store
	}
	return nil
}
