//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// emitMatchArmGuard emits the docs/122 §5.1 arm-header guard: evaluated after the
// arm's pattern test and bindings (so pattern binds are visible), branching to failBB
// when the guard is false. The builder must be positioned in the arm's body block; on
// a nil error it leaves the builder in a fresh block where the guarded body belongs.
// No-op for unguarded arms.
func (s *functionState) emitMatchArmGuard(guard ast.Expr, failBB llvm.BlockRef) error {
	if guard == nil {
		return nil
	}
	guardedBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm.guarded"))
	if err := s.emitConditionBranchWithBindings(guard, guardedBB, failBB, ast.BranchHintNone); err != nil {
		return err
	}
	llvm.PositionBuilderAtEnd(s.builder, guardedBB)
	return nil
}

// matchArmsHaveGuard reports whether any arm carries a docs/122 §5.1 guard — such a
// match cannot use the tag-switch fast path (a failed guard must fall through to the
// NEXT arm, which a one-dispatch-per-tag switch cannot express).
func matchArmsHaveGuard(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if arm.Guard != nil {
			return true
		}
	}
	return false
}

func (s *functionState) emitEnumMatch(stmt *ast.MatchStmt, enumType *semantic.EnumType) error {
	storeBinding, err := s.resolvePackedMatchStoreBinding(enumType, stmt.Value, stmt.Store)
	if err != nil {
		return err
	}
	enumValue, _, err := s.emitExpr(stmt.Value, enumType)
	if err != nil {
		return err
	}
	var decodedMatchValue llvm.ValueRef
	if enumType.Packed && packedMatchShouldEagerDecode(s.g.semanticReadView(), s.g.packedModeForEnum(enumType), enumType, stmt.Value, storeBinding, stmt.Arms) {
		decodedMatchValue, err = s.decodePackedEnumHandleWithStore(enumValue, enumType, storeBinding)
		if err != nil {
			return err
		}
	}
	preloadedCommonValues, err := s.preloadPackedMatchCommonFieldValues(enumType, stmt.Value, enumValue, decodedMatchValue, storeBinding, stmt.Arms)
	if err != nil {
		return err
	}
	matchTagValue, err := s.extractEnumTagValue(enumValue, decodedMatchValue, enumType, storeBinding)
	if err != nil {
		return err
	}
	if _, err := s.prepareNonPackedEnumMatchTemp(enumValue, enumType); err != nil {
		return err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.fail"))
	allTerminated := true
	valuePath, hasValuePath := s.packedEnumStoragePath(stmt.Value)
	if packedEnumMatchCanUseTagSwitch(enumType, stmt.Arms) {
		wildcardIndex := -1
		variantArmCount := 0
		for i, arm := range stmt.Arms {
			switch arm.Pattern.(type) {
			case *ast.MatchVariantPattern:
				variantArmCount++
			case *ast.MatchWildcardPattern:
				wildcardIndex = i
			}
		}
		var wildcardBB llvm.BlockRef
		defaultBB := failBB
		if wildcardIndex >= 0 {
			wildcardBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.wildcard"))
			defaultBB = wildcardBB
		}
		switchInst := llvm.BuildSwitch(s.builder, matchTagValue, defaultBB, llvm.Unsigned(variantArmCount))
		for i, arm := range stmt.Arms {
			pattern, ok := arm.Pattern.(*ast.MatchVariantPattern)
			if !ok {
				continue
			}
			variant, _ := s.resolveEnumArmVariant(enumType, pattern)
			tagConst, err := s.enumTagConstant(enumType, variant.Tag)
			if err != nil {
				return err
			}
			dispatchBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.dispatch"))
			bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm"))
			llvm.AddCase(switchInst, tagConst, dispatchBB)

			llvm.PositionBuilderAtEnd(s.builder, dispatchBB)
			patternFailureBB := failBB
			if wildcardBB != nil {
				patternFailureBB = wildcardBB
			}
			s.pushScope()
			armDecodedValue, armPayloadValues, err := s.emitMatchedVariantPayloadPatternTest(pattern, enumValue, decodedMatchValue, enumType, variant, storeBinding, stmt.Value, bodyBB, patternFailureBB)
			if err != nil {
				s.popScope()
				return err
			}

			llvm.PositionBuilderAtEnd(s.builder, bodyBB)
			if hasValuePath && enumType.Packed && armDecodedValue != nil {
				s.bindPackedEnumStorage(valuePath, enumType, armDecodedValue)
			}
			if hasValuePath && enumType.Packed {
				s.bindPackedEnumStoreOrigin(valuePath, enumType, storeBinding)
			}
			s.bindMatchedPackedVariantView(valuePath, arm.Pattern, enumValue, armDecodedValue, enumType, storeBinding, armPayloadValues)
			if hasValuePath && !preloadedCommonValues.empty() {
				s.bindPackedCommonFieldValues(valuePath, enumType, preloadedCommonValues)
			}
			if err := s.emitBlockInCurrentScope(arm.Body); err != nil {
				s.popScope()
				return err
			}
			s.popScope()
			if !s.currentBlockTerminated() {
				allTerminated = false
				llvm.BuildBr(s.builder, mergeBB)
			}
			_ = i
		}
		if wildcardIndex >= 0 {
			arm := stmt.Arms[wildcardIndex]
			llvm.PositionBuilderAtEnd(s.builder, wildcardBB)
			s.pushScope()
			if hasValuePath && enumType.Packed && decodedMatchValue != nil {
				s.bindPackedEnumStorage(valuePath, enumType, decodedMatchValue)
			}
			if hasValuePath && enumType.Packed {
				s.bindPackedEnumStoreOrigin(valuePath, enumType, storeBinding)
			}
			s.bindMatchedPackedVariantView(valuePath, arm.Pattern, enumValue, decodedMatchValue, enumType, storeBinding, packedPayloadValueCache{})
			if hasValuePath && !preloadedCommonValues.empty() {
				s.bindPackedCommonFieldValues(valuePath, enumType, preloadedCommonValues)
			}
			if err := s.emitBlockInCurrentScope(arm.Body); err != nil {
				s.popScope()
				return err
			}
			s.popScope()
			if !s.currentBlockTerminated() {
				allTerminated = false
				llvm.BuildBr(s.builder, mergeBB)
			}
		}

		llvm.PositionBuilderAtEnd(s.builder, failBB)
		if s.matchIsExhaustive(enumType, stmt.Arms) {
			llvm.BuildUnreachable(s.builder)
		} else {
			llvm.BuildBr(s.builder, mergeBB)
		}

		llvm.PositionBuilderAtEnd(s.builder, mergeBB)
		if allTerminated && s.matchIsExhaustive(enumType, stmt.Arms) {
			llvm.BuildUnreachable(s.builder)
		}
		return nil
	}

	for i, arm := range stmt.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm"))
		var nextBB llvm.BlockRef
		if i == len(stmt.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.next"))
		}
		s.pushScope()
		armDecodedValue, armPayloadValues, err := s.emitMatchPatternTest(arm.Pattern, enumValue, decodedMatchValue, enumType, storeBinding, stmt.Value, matchTagValue, bodyBB, nextBB)
		if err != nil {
			s.popScope()
			return err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if hasValuePath && enumType.Packed && armDecodedValue != nil {
			s.bindPackedEnumStorage(valuePath, enumType, armDecodedValue)
		}
		if hasValuePath && enumType.Packed {
			s.bindPackedEnumStoreOrigin(valuePath, enumType, storeBinding)
		}
		s.bindMatchedPackedVariantView(valuePath, arm.Pattern, enumValue, armDecodedValue, enumType, storeBinding, armPayloadValues)
		if hasValuePath && !preloadedCommonValues.empty() {
			s.bindPackedCommonFieldValues(valuePath, enumType, preloadedCommonValues)
		}
		if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
			s.popScope()
			return err
		}
		if err := s.emitBlockInCurrentScope(arm.Body); err != nil {
			s.popScope()
			return err
		}
		s.popScope()
		if !s.currentBlockTerminated() {
			allTerminated = false
			llvm.BuildBr(s.builder, mergeBB)
		}

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if s.matchIsExhaustive(enumType, stmt.Arms) {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if allTerminated && s.matchIsExhaustive(enumType, stmt.Arms) {
		llvm.BuildUnreachable(s.builder)
	}
	return nil
}
func (s *functionState) emitConstEnumMatch(stmt *ast.MatchStmt, constEnumType *semantic.ConstEnumType) error {
	if constEnumType == nil {
		return fmt.Errorf("match requires a const enum value")
	}
	if stmt.Store != nil {
		return fmt.Errorf("const enum match over %q does not take an in-store clause", constEnumType.Name)
	}
	actualType := s.exprType(stmt.Value)
	value, _, err := s.emitExpr(stmt.Value, actualType)
	if err != nil {
		return err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.fail"))
	allTerminated := true
	exhaustive := constEnumMatchIsExhaustive(constEnumType, stmt.Arms)
	for i, arm := range stmt.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm"))
		var nextBB llvm.BlockRef
		if i == len(stmt.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.next"))
		}
		s.pushScope()
		if _, _, err := s.emitMatchPatternTest(arm.Pattern, value, nil, actualType, nil, stmt.Value, nil, bodyBB, nextBB); err != nil {
			s.popScope()
			return err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
			s.popScope()
			return err
		}
		if err := s.emitBlockInCurrentScope(arm.Body); err != nil {
			s.popScope()
			return err
		}
		s.popScope()
		if !s.currentBlockTerminated() {
			allTerminated = false
			llvm.BuildBr(s.builder, mergeBB)
		}

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if exhaustive {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if allTerminated && exhaustive {
		llvm.BuildUnreachable(s.builder)
	}
	return nil
}
func errorSetMatchIsExhaustive(errorSetType *semantic.ErrorSetType, arms []ast.MatchArm) bool {
	if errorSetType == nil {
		return false
	}
	covered := make(map[string]bool, len(errorSetType.Tags))
	hasWildcard := false
	for _, arm := range arms {
		if arm.Guard != nil {
			// A guarded arm may fail at runtime; it cannot count toward exhaustiveness.
			continue
		}
		switch pattern := arm.Pattern.(type) {
		case *ast.MatchWildcardPattern:
			hasWildcard = true
		case *ast.MatchVariantPattern:
			if errorSetType.HasQualifiedTag(errorSetType.Name, pattern.Variant) {
				covered[semantic.QualifyErrorTag(errorSetType.Name, pattern.Variant)] = true
			}
		}
	}
	if hasWildcard {
		return true
	}
	for _, tag := range errorSetType.Tags {
		if !covered[tag] {
			return false
		}
	}
	return true
}
func (s *functionState) emitErrorSetMatch(stmt *ast.MatchStmt, errorSetType *semantic.ErrorSetType) error {
	if errorSetType == nil {
		return fmt.Errorf("match requires an error set value")
	}
	if stmt.Store != nil {
		return fmt.Errorf("error-set match over %q does not take an in-store clause", errorSetType.Name)
	}
	actualType := s.exprType(stmt.Value)
	value, _, err := s.emitExpr(stmt.Value, actualType)
	if err != nil {
		return err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.fail"))
	allTerminated := true
	exhaustive := errorSetMatchIsExhaustive(errorSetType, stmt.Arms)
	for i, arm := range stmt.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm"))
		var nextBB llvm.BlockRef
		if i == len(stmt.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.next"))
		}
		s.pushScope()
		if _, _, err := s.emitMatchPatternTest(arm.Pattern, value, nil, actualType, nil, stmt.Value, nil, bodyBB, nextBB); err != nil {
			s.popScope()
			return err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
			s.popScope()
			return err
		}
		if err := s.emitBlockInCurrentScope(arm.Body); err != nil {
			s.popScope()
			return err
		}
		s.popScope()
		if !s.currentBlockTerminated() {
			allTerminated = false
			llvm.BuildBr(s.builder, mergeBB)
		}

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if exhaustive {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if allTerminated && exhaustive {
		llvm.BuildUnreachable(s.builder)
	}
	return nil
}
func (s *functionState) emitMatchExpr(expr *ast.MatchExpr) (llvm.ValueRef, semantic.Type, error) {
	resultType := s.exprType(expr)
	enumType, ok := resolveMatchableEnumType(s.exprType(expr.Value))
	if ok {
		return s.emitEnumMatchExpr(expr, resultType, enumType)
	}
	constEnumType, ok := resolveMatchableConstEnumType(s.exprType(expr.Value))
	if ok {
		return s.emitConstEnumMatchExpr(expr, resultType, constEnumType)
	}
	errorSetType, ok := resolveMatchableErrorSetTypeBackend(s.exprType(expr.Value))
	if ok {
		return s.emitErrorSetMatchExpr(expr, resultType, errorSetType)
	}
	if optionalType, ok := s.exprType(expr.Value).(*semantic.OptionalType); ok {
		return s.emitOptionalMatchExpr(expr, resultType, optionalType)
	}
	if isIntegerMatchableTypeBackend(s.exprType(expr.Value)) {
		return s.emitStringMatchExpr(expr, resultType)
	}
	if isStringMatchableType(s.exprType(expr.Value)) {
		return s.emitStringMatchExpr(expr, resultType)
	}
	if resolveMatchableTupleTypeBackend(s.exprType(expr.Value)) {
		return s.emitTupleMatchExpr(expr, resultType)
	}
	if resolveMatchableStructTypeBackend(s.exprType(expr.Value)) {
		return s.emitStructMatchExpr(expr, resultType)
	}
	return nil, nil, fmt.Errorf("%s: match requires an enum, const enum, error set, optional, tree-category, string, tuple, or struct value", expr.Pos())
}
