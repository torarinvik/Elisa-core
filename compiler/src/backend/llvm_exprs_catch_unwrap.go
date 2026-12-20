//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitCatchExpr(expr *ast.CatchExpr) (llvm.ValueRef, semantic.Type, error) {
	resultType := s.exprType(expr)
	unionType, ok := s.exprType(expr.Value).(*semantic.ErrorUnionType)
	if !ok {
		return nil, nil, fmt.Errorf("catch requires an error-union operand")
	}
	fallibleValue, _, err := s.emitExpr(expr.Value, nil)
	if err != nil {
		return nil, nil, err
	}
	errorValue, err := s.extractErrorUnionCode(fallibleValue, unionType)
	if err != nil {
		return nil, nil, err
	}
	errorCode, err := s.extractErrorSetCode(errorValue, unionType.Errors)
	if err != nil {
		return nil, nil, err
	}
	zeroCode, err := s.errorCodeConstant(0)
	if err != nil {
		return nil, nil, err
	}
	successCond := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), errorCode, zeroCode, cStringFree("catch.ok"))
	var errorBindingArm *ast.CatchArm
	for i := range expr.Arms {
		if expr.Arms[i].ErrorBinding {
			errorBindingArm = &expr.Arms[i]
			break
		}
	}
	successBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.value"))
	dispatchBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.dispatch"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.merge"))
	failName := "catch.fail"
	if errorBindingArm != nil {
		failName = "catch.error"
	}
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(failName))
	llvm.BuildCondBr(s.builder, successCond, successBB, dispatchBB)

	incomingValues := make([]llvm.ValueRef, 0, len(expr.Arms)+1)
	incomingBlocks := make([]llvm.BlockRef, 0, len(expr.Arms)+1)
	covered := map[string]bool{}

	llvm.PositionBuilderAtEnd(s.builder, successBB)
	s.pushScope()
	// A void error union has no success payload to bind; only extract+bind when the
	// ok value is non-void (otherwise extractErrorUnionPayload would fail).
	if !isVoidType(unionType.Value) {
		successValue, err := s.extractErrorUnionPayload(fallibleValue, unionType)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		successPtr, err := s.emitStackTempValue(successValue, unionType.Value, "catch.value")
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		s.defineBinding(expr.Success.Name, valueBinding{ptr: successPtr, typ: unionType.Value, mutable: false})
		// The successful arm owns its payload. A move or explicit destroy
		// disarms this cleanup just as it does for an ordinary local.
		if _, err := s.registerDropCleanup(expr.Success.Name, successPtr, unionType.Value); err != nil {
			s.popScope()
			return nil, nil, err
		}
	}
	armValue, reachable, err := s.emitMatchExprArmBody(expr.Success.Body, resultType)
	if err != nil {
		s.popScope()
		return nil, nil, err
	}
	if reachable && !s.currentBlockTerminated() {
		armEnd := llvm.GetInsertBlock(s.builder)
		incomingBlocks = append(incomingBlocks, armEnd)
		if !isVoidType(resultType) {
			incomingValues = append(incomingValues, armValue)
		}
		llvm.BuildBr(s.builder, mergeBB)
	}
	s.popScope()

	llvm.PositionBuilderAtEnd(s.builder, dispatchBB)
	if catchArmsHaveGuard(expr.Arms) {
		arms := catchArmIncoming{values: incomingValues, blocks: incomingBlocks}
		if err := s.emitGuardedCatchArms(expr.Arms, unionType, errorValue, errorCode, resultType, mergeBB, failBB, &arms); err != nil {
			return nil, nil, err
		}
		return s.finishCatchMerge(mergeBB, arms.values, arms.blocks, resultType)
	}
	switchInst := llvm.BuildSwitch(s.builder, errorCode, failBB, llvm.Unsigned(len(expr.Arms)))
	for _, arm := range expr.Arms {
		if arm.ErrorBinding {
			continue
		}
		matchedTag, ok := semantic.MatchCatchArmTag(unionType.Errors, arm.Name, s.currentNamespace())
		if !ok {
			return nil, nil, fmt.Errorf("catch arm %q does not match %s", arm.Name, semantic.ErrorSetDiagnosticName(unionType.Errors))
		}
		if covered[matchedTag] {
			continue
		}
		covered[matchedTag] = true
		code, ok := unionType.Errors.TagCode(matchedTag)
		if !ok {
			return nil, nil, fmt.Errorf("missing error tag code for %s", matchedTag)
		}
		tagConst, err := s.errorCodeConstant(code)
		if err != nil {
			return nil, nil, err
		}
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("catch.arm"))
		llvm.AddCase(switchInst, tagConst, bodyBB)
		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		s.pushScope()
		if err := s.bindCatchArmPayload(arm, unionType, errorValue, matchedTag); err != nil {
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
			incomingBlocks = append(incomingBlocks, armEnd)
			if !isVoidType(resultType) {
				incomingValues = append(incomingValues, armValue)
			}
			llvm.BuildBr(s.builder, mergeBB)
		}
		s.popScope()
	}

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if errorBindingArm != nil {
		s.pushScope()
		errorPtr, err := s.emitStackTempValue(errorValue, unionType.Errors, "catch.error")
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		s.defineBinding(errorBindingArm.Name, valueBinding{ptr: errorPtr, typ: unionType.Errors, mutable: false})
		armValue, reachable, err := s.emitMatchExprArmBody(errorBindingArm.Body, resultType)
		if err != nil {
			s.popScope()
			return nil, nil, err
		}
		if reachable && !s.currentBlockTerminated() {
			armEnd := llvm.GetInsertBlock(s.builder)
			incomingBlocks = append(incomingBlocks, armEnd)
			if !isVoidType(resultType) {
				incomingValues = append(incomingValues, armValue)
			}
			llvm.BuildBr(s.builder, mergeBB)
		}
		s.popScope()
	} else if len(covered) == len(unionType.Errors.Tags) || semantic.IsNeverType(resultType) {
		llvm.BuildUnreachable(s.builder)
	} else {
		failEnd := llvm.GetInsertBlock(s.builder)
		incomingBlocks = append(incomingBlocks, failEnd)
		if !isVoidType(resultType) {
			llvmType, err := s.g.lowerType(resultType)
			if err != nil {
				return nil, nil, err
			}
			incomingValues = append(incomingValues, llvm.GetUndef(llvmType))
		}
		llvm.BuildBr(s.builder, mergeBB)
	}

	return s.finishCatchMerge(mergeBB, incomingValues, incomingBlocks, resultType)
}

// finishCatchMerge joins the values of every catch arm that reaches the merge block.
func (s *functionState) finishCatchMerge(mergeBB llvm.BlockRef, incomingValues []llvm.ValueRef, incomingBlocks []llvm.BlockRef, resultType semantic.Type) (llvm.ValueRef, semantic.Type, error) {
	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(incomingBlocks) == 0 {
		llvm.BuildUnreachable(s.builder)
		return nil, resultType, nil
	}
	if isVoidType(resultType) {
		return nil, resultType, nil
	}
	if len(incomingValues) == 1 || semantic.IsNeverType(resultType) {
		return incomingValues[0], resultType, nil
	}
	phiType, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, nil, err
	}
	phi := llvm.BuildPhi(s.builder, phiType, cStringFree("catchphi"))
	llvm.AddIncoming(phi, llvmValueSlicePtr(incomingValues), llvmBlockSlicePtr(incomingBlocks), llvm.Unsigned(len(incomingValues)))
	return phi, resultType, nil
}
func (s *functionState) emitUnwrapElseExpr(expr *ast.UnwrapElseExpr) (llvm.ValueRef, semantic.Type, error) {
	valueType := s.exprType(expr.Value)
	resultType := s.exprType(expr)
	value, _, err := s.emitExpr(expr.Value, valueType)
	if err != nil {
		return nil, nil, err
	}
	var okCond llvm.ValueRef
	var okValue llvm.ValueRef
	switch t := valueType.(type) {
	case *semantic.RefType:
		llvmRefType, err := s.g.lowerType(valueType)
		if err != nil {
			return nil, nil, err
		}
		nullValue := llvm.ConstNull(llvmRefType)
		okCond = llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), value, nullValue, cStringFree("unwrap.nonnull"))
		okValue = value
	case *semantic.OptionalType:
		okCond, err = s.extractOptionalPresent(value, t)
		if err != nil {
			return nil, nil, err
		}
		if !isVoidType(resultType) {
			okValue, err = s.extractOptionalPayload(value, t)
			if err != nil {
				return nil, nil, err
			}
		}
	default:
		return nil, nil, fmt.Errorf("else recovery requires an optional value or nullable ref")
	}
	okBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("unwrap.ok"))
	fallbackBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("unwrap.fallback"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("unwrap.merge"))
	llvm.BuildCondBr(s.builder, okCond, okBB, fallbackBB)

	incomingValues := make([]llvm.ValueRef, 0, 2)
	incomingBlocks := make([]llvm.BlockRef, 0, 2)

	llvm.PositionBuilderAtEnd(s.builder, okBB)
	if !s.currentBlockTerminated() {
		okEnd := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, mergeBB)
		if !isVoidType(resultType) {
			incomingValues = append(incomingValues, okValue)
		}
		incomingBlocks = append(incomingBlocks, okEnd)
	}

	llvm.PositionBuilderAtEnd(s.builder, fallbackBB)
	recovery := astRecoveryClauseForExpr(expr.Recovery, expr.Fallback, expr.Position)
	fallbackValue, reachable, err := s.emitRecoveryClause(recovery, resultType, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	if reachable && !s.currentBlockTerminated() {
		fallbackEnd := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, mergeBB)
		if !isVoidType(resultType) {
			incomingValues = append(incomingValues, fallbackValue)
		}
		incomingBlocks = append(incomingBlocks, fallbackEnd)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(incomingBlocks) == 0 {
		llvm.BuildUnreachable(s.builder)
		return nil, resultType, nil
	}
	if isVoidType(resultType) {
		return nil, resultType, nil
	}
	if len(incomingValues) == 1 {
		return incomingValues[0], resultType, nil
	}
	phiType, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, nil, err
	}
	phi := llvm.BuildPhi(s.builder, phiType, cStringFree("unwrapphi"))
	llvm.AddIncoming(phi, llvmValueSlicePtr(incomingValues), llvmBlockSlicePtr(incomingBlocks), llvm.Unsigned(len(incomingValues)))
	return phi, resultType, nil
}
