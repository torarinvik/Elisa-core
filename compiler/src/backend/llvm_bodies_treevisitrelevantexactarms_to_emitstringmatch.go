//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

func matchHasWildcard(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if arm.Guard != nil {
			// A guarded arm may fail at runtime; it cannot count toward exhaustiveness.
			continue
		}
		// `_`, or an irrefutable struct pattern (`Item{v}:` — every field a binding or
		// `_`), which matches every value of its struct scrutinee. The analyzer's
		// fall-through rule uses the same predicate.
		if semantic.MatchPatternIsIrrefutable(arm.Pattern) {
			return true
		}
	}
	return false
}
func (s *functionState) emitStringMatch(stmt *ast.MatchStmt) error {
	actualType := s.exprType(stmt.Value)
	actualValue, _, err := s.emitExpr(stmt.Value, actualType)
	if err != nil {
		return err
	}
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.end"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.fail"))
	allTerminated := true
	for i, arm := range stmt.Arms {
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.arm"))
		var nextBB llvm.BlockRef
		if i == len(stmt.Arms)-1 {
			nextBB = failBB
		} else {
			nextBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("match.next"))
		}
		s.pushScope()
		if err := s.emitStringMatchPatternTest(arm.Pattern, actualValue, stmt.Value, actualType, bodyBB, nextBB); err != nil {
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

	hasWildcard := matchHasWildcard(stmt.Arms)
	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if hasWildcard {
		llvm.BuildUnreachable(s.builder)
	} else {
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if allTerminated && hasWildcard {
		llvm.BuildUnreachable(s.builder)
	}
	return nil
}
