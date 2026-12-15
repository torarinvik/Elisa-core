//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func backendMatchPatternIsNull(pattern ast.MatchPattern) bool {
	literal, ok := pattern.(*ast.MatchLiteralPattern)
	if !ok || literal == nil {
		return false
	}
	_, ok = literal.Value.(*ast.NullLit)
	return ok
}

func optionalMatchHasNullArm(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if arm.Guard != nil {
			continue
		}
		if backendMatchPatternIsNull(arm.Pattern) {
			return true
		}
	}
	return false
}

// docs/122 §4: an unguarded `_` discharges coverage everywhere, absence included.
func optionalMatchHasUnguardedWildcard(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if _, ok := arm.Pattern.(*ast.MatchWildcardPattern); ok && arm.Guard == nil {
			return true
		}
	}
	return false
}

func optionalMatchExhaustive(arms []ast.MatchArm, payloadCovered bool) bool {
	return optionalMatchHasUnguardedWildcard(arms) || (optionalMatchHasNullArm(arms) && payloadCovered)
}

// A payload pattern is total when lowering emitted a direct branch to the
// arm. This distinguishes a plain binder from a predicate or narrowed enum
// category, even though they can share the same syntax node.
func optionalPayloadTestAlwaysMatches(testBB, bodyBB llvm.BlockRef) bool {
	term := llvm.GetBasicBlockTerminator(testBB)
	return term != nil && llvm.GetNumSuccessors(term) == 1 && llvm.GetSuccessor(term, 0) == bodyBB
}

func (s *functionState) emitOptionalMatch(stmt *ast.MatchStmt, optionalType *semantic.OptionalType) error {
	if stmt.Store != nil {
		return fmt.Errorf("optional match does not take an in-store clause")
	}
	optionalValue, _, err := s.emitExpr(stmt.Value, optionalType)
	if err != nil {
		return err
	}
	presentValue, err := s.extractOptionalPresent(optionalValue, optionalType)
	if err != nil {
		return err
	}
	payloadValue, err := s.extractOptionalPayload(optionalValue, optionalType)
	if err != nil {
		return err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.fail"))
	allTerminated := true
	payloadCovered := false
	for i, arm := range stmt.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.arm"))
		var nextBB llvm.BlockRef
		if i == len(stmt.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.next"))
		}
		s.pushScope()
		if _, wildcard := arm.Pattern.(*ast.MatchWildcardPattern); wildcard {
			// `_` matches absence too; only its guard may send control onward.
			llvm.BuildBr(s.builder, bodyBB)
		} else if backendMatchPatternIsNull(arm.Pattern) {
			absentValue := llvm.BuildNot(s.builder, presentValue, cStringFree("match.optional.absent"))
			llvm.BuildCondBr(s.builder, absentValue, bodyBB, nextBB)
		} else {
			payloadTestBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.payload"))
			llvm.BuildCondBr(s.builder, presentValue, payloadTestBB, nextBB)
			llvm.PositionBuilderAtEnd(s.builder, payloadTestBB)
			if _, _, err := s.emitMatchPatternTest(arm.Pattern, payloadValue, nil, optionalType.Value, nil, nil, nil, bodyBB, nextBB); err != nil {
				s.popScope()
				return err
			}
			if arm.Guard == nil && optionalPayloadTestAlwaysMatches(payloadTestBB, bodyBB) {
				payloadCovered = true
			}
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

	exhaustive := optionalMatchExhaustive(stmt.Arms, payloadCovered)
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

func (s *functionState) emitOptionalMatchExpr(expr *ast.MatchExpr, resultType semantic.Type, optionalType *semantic.OptionalType) (llvm.ValueRef, semantic.Type, error) {
	if expr.Store != nil {
		return nil, nil, fmt.Errorf("optional match does not take an in-store clause")
	}
	optionalValue, _, err := s.emitExpr(expr.Value, optionalType)
	if err != nil {
		return nil, nil, err
	}
	presentValue, err := s.extractOptionalPresent(optionalValue, optionalType)
	if err != nil {
		return nil, nil, err
	}
	payloadValue, err := s.extractOptionalPayload(optionalValue, optionalType)
	if err != nil {
		return nil, nil, err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.expr.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.expr.fail"))
	incomingValues := make([]llvm.ValueRef, 0, len(expr.Arms)+1)
	incomingBlocks := make([]llvm.BlockRef, 0, len(expr.Arms)+1)
	payloadCovered := false
	for i, arm := range expr.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.expr.arm"))
		var nextBB llvm.BlockRef
		if i == len(expr.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.expr.next"))
		}
		s.pushScope()
		if _, wildcard := arm.Pattern.(*ast.MatchWildcardPattern); wildcard {
			// `_` matches absence too; only its guard may send control onward.
			llvm.BuildBr(s.builder, bodyBB)
		} else if backendMatchPatternIsNull(arm.Pattern) {
			absentValue := llvm.BuildNot(s.builder, presentValue, cStringFree("match.optional.expr.absent"))
			llvm.BuildCondBr(s.builder, absentValue, bodyBB, nextBB)
		} else {
			payloadTestBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.optional.expr.payload"))
			llvm.BuildCondBr(s.builder, presentValue, payloadTestBB, nextBB)
			llvm.PositionBuilderAtEnd(s.builder, payloadTestBB)
			if _, _, err := s.emitMatchPatternTest(arm.Pattern, payloadValue, nil, optionalType.Value, nil, nil, nil, bodyBB, nextBB); err != nil {
				s.popScope()
				return nil, nil, err
			}
			if arm.Guard == nil && optionalPayloadTestAlwaysMatches(payloadTestBB, bodyBB) {
				payloadCovered = true
			}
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

	exhaustive := optionalMatchExhaustive(expr.Arms, payloadCovered)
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
	phi := llvm.BuildPhi(s.builder, llvmType, cStringFree("match.optional.expr.result"))
	llvm.AddIncoming(phi, &incomingValues[0], &incomingBlocks[0], llvm.Unsigned(len(incomingValues)))
	return phi, resultType, nil
}
