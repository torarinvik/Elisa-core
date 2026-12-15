//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
	"strings"
)

// resolveEnumArmVariant resolves a match arm's variant against the scrutinee enum or, for a sealed
// hierarchy (docs/77), against the refinement the arm names (`Mono.Black` while matching a `Color`).
// Semantic analysis has already validated the arm, so this trusts the qualified name.
func (s *functionState) resolveEnumArmVariant(enumType *semantic.EnumType, pattern *ast.MatchVariantPattern) (*semantic.EnumVariant, bool) {
	owner := enumType
	if pattern.EnumName != "" && pattern.EnumName != enumType.Name {
		// The pattern keeps its source spelling; canonical names use `.` and
		// carry the module prefix, so `Ui::Container` and a bare `Container`
		// written inside `module Ui` both have to find `Ui.Container`.
		wanted := strings.ReplaceAll(pattern.EnumName, "::", ".")
		if resolved, ok := s.g.namedType(wanted).(*semantic.EnumType); ok && resolved != nil {
			owner = resolved
		} else if refinement := findEnumRefinementNamed(enumType, wanted); refinement != nil {
			owner = refinement
		}
	}
	return owner.Variant(pattern.Variant)
}

// findEnumRefinementNamed walks the sealed hierarchy below root for the
// refinement whose canonical name is `name` or ends in `.name`.
func findEnumRefinementNamed(root *semantic.EnumType, name string) *semantic.EnumType {
	for _, child := range root.Children {
		if child.Name == name || strings.HasSuffix(child.Name, "."+name) {
			return child
		}
		if found := findEnumRefinementNamed(child, name); found != nil {
			return found
		}
	}
	return nil
}

func (s *functionState) emitEnumMatchExpr(expr *ast.MatchExpr, resultType semantic.Type, enumType *semantic.EnumType) (llvm.ValueRef, semantic.Type, error) {
	resultSize, err := s.g.abiSizeOfType(resultType)
	if err != nil {
		return nil, nil, err
	}
	spillLargeResult := resultSize >= largeCompilerTempHeapThresholdBytes && !semantic.IsNeverType(resultType)
	var resultSlot llvm.ValueRef
	if spillLargeResult {
		resultSlot, err = s.createTempStorage("match.expr.result", resultType)
		if err != nil {
			return nil, nil, err
		}
	}
	recordIncoming := func(value llvm.ValueRef, block llvm.BlockRef, values *[]llvm.ValueRef, blocks *[]llvm.BlockRef) error {
		if spillLargeResult {
			if storeErr := s.storeValue(resultSlot, value, resultType, "match.expr.result.store"); storeErr != nil {
				return storeErr
			}
		}
		*values = append(*values, value)
		*blocks = append(*blocks, block)
		return nil
	}
	finishResult := func(values []llvm.ValueRef, blocks []llvm.BlockRef) (llvm.ValueRef, semantic.Type, error) {
		if spillLargeResult {
			value, loadErr := s.loadValue(resultSlot, resultType, "match.expr.result.load")
			return value, resultType, loadErr
		}
		if len(values) == 1 || semantic.IsNeverType(resultType) {
			return values[0], resultType, nil
		}
		llvmType, lowerErr := s.g.lowerType(resultType)
		if lowerErr != nil {
			return nil, nil, lowerErr
		}
		phi := llvm.BuildPhi(s.builder, llvmType, cStringFree("match.expr.phi"))
		llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
		return phi, resultType, nil
	}
	storeBinding, err := s.resolvePackedMatchStoreBinding(enumType, expr.Value, expr.Store)
	if err != nil {
		return nil, nil, err
	}
	enumValue, _, err := s.emitExpr(expr.Value, enumType)
	if err != nil {
		return nil, nil, err
	}
	var decodedMatchValue llvm.ValueRef
	if enumType.Packed && packedMatchShouldEagerDecode(s.g.semanticReadView(), s.g.packedModeForEnum(enumType), enumType, expr.Value, storeBinding, expr.Arms) {
		decodedMatchValue, err = s.decodePackedEnumHandleWithStore(enumValue, enumType, storeBinding)
		if err != nil {
			return nil, nil, err
		}
	}
	preloadedCommonValues, err := s.preloadPackedMatchCommonFieldValues(enumType, expr.Value, enumValue, decodedMatchValue, storeBinding, expr.Arms)
	if err != nil {
		return nil, nil, err
	}
	matchTagValue, err := s.extractEnumTagValue(enumValue, decodedMatchValue, enumType, storeBinding)
	if err != nil {
		return nil, nil, err
	}
	if _, err := s.prepareNonPackedEnumMatchTemp(enumValue, enumType); err != nil {
		return nil, nil, err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.fail"))
	incomingValues := make([]llvm.ValueRef, 0, len(expr.Arms)+1)
	incomingBlocks := make([]llvm.BlockRef, 0, len(expr.Arms)+1)
	valuePath, hasValuePath := s.packedEnumStoragePath(expr.Value)
	valueIdent, hasValueIdent := expr.Value.(*ast.Ident)
	exhaustive := s.matchIsExhaustive(enumType, expr.Arms)
	if packedEnumMatchCanUseTagSwitch(enumType, expr.Arms) {
		wildcardIndex := -1
		variantArmCount := 0
		for i, arm := range expr.Arms {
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
			wildcardBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.wildcard"))
			defaultBB = wildcardBB
		}
		switchInst := llvm.BuildSwitch(s.builder, matchTagValue, defaultBB, llvm.Unsigned(variantArmCount))
		for _, arm := range expr.Arms {
			pattern, ok := arm.Pattern.(*ast.MatchVariantPattern)
			if !ok {
				continue
			}
			variant, _ := s.resolveEnumArmVariant(enumType, pattern)
			tagConst, err := s.enumTagConstant(enumType, variant.Tag)
			if err != nil {
				return nil, nil, err
			}
			dispatchBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.dispatch"))
			bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.arm"))
			llvm.AddCase(switchInst, tagConst, dispatchBB)

			llvm.PositionBuilderAtEnd(s.builder, dispatchBB)
			patternFailureBB := failBB
			if wildcardBB != nil {
				patternFailureBB = wildcardBB
			}
			s.pushScope()
			armDecodedValue, armPayloadValues, err := s.emitMatchedVariantPayloadPatternTest(pattern, enumValue, decodedMatchValue, enumType, variant, storeBinding, expr.Value, bodyBB, patternFailureBB)
			if err != nil {
				s.popScope()
				return nil, nil, err
			}

			llvm.PositionBuilderAtEnd(s.builder, bodyBB)
			if hasValueIdent && enumType.Packed && armDecodedValue != nil {
				s.bindPackedEnumStorage(valueIdent.Name, enumType, armDecodedValue)
			}
			if hasValuePath && enumType.Packed {
				s.bindPackedEnumStoreOrigin(valuePath, enumType, storeBinding)
			}
			s.bindMatchedPackedVariantView(valuePath, arm.Pattern, enumValue, armDecodedValue, enumType, storeBinding, armPayloadValues)
			if hasValuePath && !preloadedCommonValues.empty() {
				s.bindPackedCommonFieldValues(valuePath, enumType, preloadedCommonValues)
			}
			armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
			if err != nil {
				s.popScope()
				return nil, nil, err
			}
			if reachable && !s.currentBlockTerminated() {
				armEnd := llvm.GetInsertBlock(s.builder)
				if err := recordIncoming(armValue, armEnd, &incomingValues, &incomingBlocks); err != nil {
					s.popScope()
					return nil, nil, err
				}
				llvm.BuildBr(s.builder, mergeBB)
			}
			s.popScope()
		}
		if wildcardIndex >= 0 {
			arm := expr.Arms[wildcardIndex]
			llvm.PositionBuilderAtEnd(s.builder, wildcardBB)
			s.pushScope()
			if hasValueIdent && enumType.Packed && decodedMatchValue != nil {
				s.bindPackedEnumStorage(valueIdent.Name, enumType, decodedMatchValue)
			}
			if hasValuePath && enumType.Packed {
				s.bindPackedEnumStoreOrigin(valuePath, enumType, storeBinding)
			}
			s.bindMatchedPackedVariantView(valuePath, arm.Pattern, enumValue, decodedMatchValue, enumType, storeBinding, packedPayloadValueCache{})
			if hasValuePath && !preloadedCommonValues.empty() {
				s.bindPackedCommonFieldValues(valuePath, enumType, preloadedCommonValues)
			}
			armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
			if err != nil {
				s.popScope()
				return nil, nil, err
			}
			if reachable && !s.currentBlockTerminated() {
				armEnd := llvm.GetInsertBlock(s.builder)
				if err := recordIncoming(armValue, armEnd, &incomingValues, &incomingBlocks); err != nil {
					s.popScope()
					return nil, nil, err
				}
				llvm.BuildBr(s.builder, mergeBB)
			}
			s.popScope()
		}

		llvm.PositionBuilderAtEnd(s.builder, failBB)
		if semantic.IsNeverType(resultType) || exhaustive {
			llvm.BuildUnreachable(s.builder)
		} else {
			llvmType, err := s.g.lowerType(resultType)
			if err != nil {
				return nil, nil, err
			}
			undefValue := llvm.GetUndef(llvmType)
			failEnd := llvm.GetInsertBlock(s.builder)
			incomingValues = append(incomingValues, undefValue)
			incomingBlocks = append(incomingBlocks, failEnd)
			llvm.BuildBr(s.builder, mergeBB)
		}

		llvm.PositionBuilderAtEnd(s.builder, mergeBB)
		if len(incomingValues) == 0 {
			llvm.BuildUnreachable(s.builder)
			return nil, resultType, nil
		}
		return finishResult(incomingValues, incomingBlocks)
	}
	for i, arm := range expr.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.arm"))
		var nextBB llvm.BlockRef
		if i == len(expr.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.next"))
		}
		s.pushScope()
		armDecodedValue, armPayloadValues, err := s.emitMatchPatternTest(arm.Pattern, enumValue, decodedMatchValue, enumType, storeBinding, expr.Value, matchTagValue, bodyBB, nextBB)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if hasValueIdent && enumType.Packed && armDecodedValue != nil {
			s.bindPackedEnumStorage(valueIdent.Name, enumType, armDecodedValue)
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
			return nil, nil, err
		}
		armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		if reachable && !s.currentBlockTerminated() {
			armEnd := llvm.GetInsertBlock(s.builder)
			if err := recordIncoming(armValue, armEnd, &incomingValues, &incomingBlocks); err != nil {
				s.popScope()
				return nil, nil, err
			}
			llvm.BuildBr(s.builder, mergeBB)
		}
		s.popScope()

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if semantic.IsNeverType(resultType) || exhaustive {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvmType, err := s.g.lowerType(resultType)
		if err != nil {
			return nil, nil, err
		}
		undefValue := llvm.GetUndef(llvmType)
		failEnd := llvm.GetInsertBlock(s.builder)
		incomingValues = append(incomingValues, undefValue)
		incomingBlocks = append(incomingBlocks, failEnd)
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(incomingValues) == 0 {
		llvm.BuildUnreachable(s.builder)
		return nil, resultType, nil
	}
	return finishResult(incomingValues, incomingBlocks)
}
func (s *functionState) emitConstEnumMatchExpr(expr *ast.MatchExpr, resultType semantic.Type, constEnumType *semantic.ConstEnumType) (llvm.ValueRef, semantic.Type, error) {
	if constEnumType == nil {
		return nil, nil, fmt.Errorf("match requires a const enum value")
	}
	if expr.Store != nil {
		return nil, nil, fmt.Errorf("const enum match over %q does not take an in-store clause", constEnumType.Name)
	}
	actualType := s.exprType(expr.Value)
	value, _, err := s.emitExpr(expr.Value, actualType)
	if err != nil {
		return nil, nil, err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.fail"))
	incomingValues := make([]llvm.ValueRef, 0, len(expr.Arms)+1)
	incomingBlocks := make([]llvm.BlockRef, 0, len(expr.Arms)+1)
	exhaustive := constEnumMatchIsExhaustive(constEnumType, expr.Arms)
	for i, arm := range expr.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.arm"))
		var nextBB llvm.BlockRef
		if i == len(expr.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.next"))
		}
		s.pushScope()
		if _, _, err := s.emitMatchPatternTest(arm.Pattern, value, nil, actualType, nil, expr.Value, nil, bodyBB, nextBB); err != nil {
			s.popScope()
			return nil, nil, err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
			s.popScope()
			return nil, nil, err
		}
		armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		if reachable && !s.currentBlockTerminated() {
			armEnd := llvm.GetInsertBlock(s.builder)
			incomingValues = append(incomingValues, armValue)
			incomingBlocks = append(incomingBlocks, armEnd)
			llvm.BuildBr(s.builder, mergeBB)
		}
		s.popScope()

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if exhaustive || semantic.IsNeverType(resultType) {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvmType, err := s.g.lowerType(resultType)
		if err != nil {
			return nil, nil, err
		}
		undefValue := llvm.GetUndef(llvmType)
		failEnd := llvm.GetInsertBlock(s.builder)
		incomingValues = append(incomingValues, undefValue)
		incomingBlocks = append(incomingBlocks, failEnd)
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(incomingValues) == 0 {
		llvm.BuildUnreachable(s.builder)
		return nil, resultType, nil
	}
	if len(incomingValues) == 1 || semantic.IsNeverType(resultType) {
		return incomingValues[0], resultType, nil
	}
	llvmType, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, nil, err
	}
	phi := llvm.BuildPhi(s.builder, llvmType, cStringFree("match.expr.phi"))
	llvm.AddIncoming(phi, llvmValueSlicePtr(incomingValues), llvmBlockSlicePtr(incomingBlocks), llvm.Unsigned(len(incomingValues)))
	return phi, resultType, nil
}
func (s *functionState) emitErrorSetMatchExpr(expr *ast.MatchExpr, resultType semantic.Type, errorSetType *semantic.ErrorSetType) (llvm.ValueRef, semantic.Type, error) {
	if errorSetType == nil {
		return nil, nil, fmt.Errorf("match requires an error set value")
	}
	if expr.Store != nil {
		return nil, nil, fmt.Errorf("error-set match over %q does not take an in-store clause", errorSetType.Name)
	}
	actualType := s.exprType(expr.Value)
	value, _, err := s.emitExpr(expr.Value, actualType)
	if err != nil {
		return nil, nil, err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.fail"))
	incomingValues := make([]llvm.ValueRef, 0, len(expr.Arms)+1)
	incomingBlocks := make([]llvm.BlockRef, 0, len(expr.Arms)+1)
	exhaustive := errorSetMatchIsExhaustive(errorSetType, expr.Arms)
	for i, arm := range expr.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.arm"))
		var nextBB llvm.BlockRef
		if i == len(expr.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.expr.next"))
		}
		s.pushScope()
		if _, _, err := s.emitMatchPatternTest(arm.Pattern, value, nil, actualType, nil, expr.Value, nil, bodyBB, nextBB); err != nil {
			s.popScope()
			return nil, nil, err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		if err := s.emitMatchArmGuard(arm.Guard, nextBB); err != nil {
			s.popScope()
			return nil, nil, err
		}
		armValue, reachable, err := s.emitMatchExprArmBody(arm.Body, resultType)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		if reachable && !s.currentBlockTerminated() {
			armEnd := llvm.GetInsertBlock(s.builder)
			incomingValues = append(incomingValues, armValue)
			incomingBlocks = append(incomingBlocks, armEnd)
			llvm.BuildBr(s.builder, mergeBB)
		}
		s.popScope()

		if nextBB != mergeBB {
			llvm.PositionBuilderAtEnd(s.builder, nextBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if exhaustive || semantic.IsNeverType(resultType) {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvmType, err := s.g.lowerType(resultType)
		if err != nil {
			return nil, nil, err
		}
		undefValue := llvm.GetUndef(llvmType)
		failEnd := llvm.GetInsertBlock(s.builder)
		incomingValues = append(incomingValues, undefValue)
		incomingBlocks = append(incomingBlocks, failEnd)
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(incomingValues) == 0 {
		llvm.BuildUnreachable(s.builder)
		return nil, resultType, nil
	}
	if len(incomingValues) == 1 || semantic.IsNeverType(resultType) {
		return incomingValues[0], resultType, nil
	}
	llvmType, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, nil, err
	}
	phi := llvm.BuildPhi(s.builder, llvmType, cStringFree("match.expr.phi"))
	llvm.AddIncoming(phi, llvmValueSlicePtr(incomingValues), llvmBlockSlicePtr(incomingBlocks), llvm.Unsigned(len(incomingValues)))
	return phi, resultType, nil
}
