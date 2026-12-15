//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"fmt"
	"unsafe"
)

func invertBranchHint(hint ast.BranchHint) ast.BranchHint {
	switch hint {
	case ast.BranchHintLikely:
		return ast.BranchHintUnlikely
	case ast.BranchHintUnlikely:
		return ast.BranchHintLikely
	default:
		return hint
	}
}

// Value-form lowering retains short-circuit evaluation while giving LLVM a
// simpler boolean expression to optimize. Keep pattern tests, overloaded
// operators and expressions with effects on the binding-aware branch path.
func simpleConditionValue(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.Ident, *ast.IntLit, *ast.BoolLit, *ast.NullLit:
		return true
	case *ast.ParenExpr:
		return simpleConditionValue(n.Inner)
	case *ast.UnaryExpr:
		return n.LoweredCall == nil && (n.Op == lexer.TOKEN_NOT || n.Op == lexer.TOKEN_MINUS) && simpleConditionValue(n.Operand)
	case *ast.BinaryExpr:
		if n.LoweredCall != nil {
			return false
		}
		switch n.Op {
		case lexer.TOKEN_AND, lexer.TOKEN_OR, lexer.TOKEN_EQEQ, lexer.TOKEN_BANGEQ,
			lexer.TOKEN_LT, lexer.TOKEN_LTEQ, lexer.TOKEN_GT, lexer.TOKEN_GTEQ,
			lexer.TOKEN_PLUS, lexer.TOKEN_MINUS, lexer.TOKEN_STAR, lexer.TOKEN_SLASH, lexer.TOKEN_PERCENT:
			return simpleConditionValue(n.Left) && simpleConditionValue(n.Right)
		}
	}
	return false
}

func (s *functionState) emitSimpleConditionBranch(expr ast.Expr, trueBB, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	if n, ok := expr.(*ast.BinaryExpr); ok && (n.Op == lexer.TOKEN_AND || n.Op == lexer.TOKEN_OR) && simpleConditionValue(expr) {
		cond, _, err := s.emitExpr(expr, s.g.namedType("bool"))
		if err != nil {
			return err
		}
		s.buildCondBrWithHint(cond, trueBB, falseBB, hint)
		return nil
	}
	return s.emitConditionBranchWithBindings(expr, trueBB, falseBB, hint)
}

// emitConditionBranchWithBindings branches on a condition and declares the names it binds in
// the current scope, where the true branch and the right side of an `and` see them.
func (s *functionState) emitConditionBranchWithBindings(expr ast.Expr, trueBB llvm.BlockRef, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return s.emitConditionBranchWithBindings(n.Inner, trueBB, falseBB, hint)
	case *ast.OptionalBindExpr:
		return s.emitOptionalBindCondition(n, trueBB, falseBB, hint)
	case *ast.UnaryExpr:
		if n.Op == lexer.TOKEN_NOT {
			// The true branch of a negation is the one where the operand bound nothing.
			s.pushScope()
			defer s.popScope()
			return s.emitConditionBranchWithBindings(n.Operand, falseBB, trueBB, invertBranchHint(hint))
		}
	case *ast.BinaryExpr:
		switch n.Op {
		case lexer.TOKEN_AND:
			rhsBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cond.and.rhs"))
			if err := s.emitConditionBranchWithBindings(n.Left, rhsBB, falseBB, hint); err != nil {
				return err
			}
			llvm.PositionBuilderAtEnd(s.builder, rhsBB)
			return s.emitConditionBranchWithBindings(n.Right, trueBB, falseBB, ast.BranchHintNone)
		case lexer.TOKEN_OR:
			return s.emitOrConditionBranch(n, trueBB, falseBB, hint)
		case lexer.TOKEN_IS:
			if alias, aliasType, ok := s.conditionAliasBindingType(n.Right, s.exprType(n.Left)); ok && backendConditionAliasNeedsValueSlot(aliasType) {
				return s.emitAliasedConditionBranch(n, alias, aliasType, trueBB, falseBB, hint)
			}
		}
	}
	return s.emitConditionTestBranch(expr, trueBB, falseBB, hint)
}

// emitAliasedConditionBranch lowers `value is Target as alias`: the alias names the tested value.
func (s *functionState) emitAliasedConditionBranch(expr *ast.BinaryExpr, alias string, aliasType semantic.Type, trueBB, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	aliasBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cond.alias"))
	if err := s.emitConditionTestBranch(expr, aliasBB, falseBB, hint); err != nil {
		return err
	}
	llvm.PositionBuilderAtEnd(s.builder, aliasBB)
	value, _, err := s.emitExpr(expr.Left, aliasType)
	if err != nil {
		return err
	}
	if err := s.bindPatternName(alias, value, aliasType); err != nil {
		return err
	}
	llvm.BuildBr(s.builder, trueBB)
	return nil
}

func (s *functionState) emitConditionTestBranch(expr ast.Expr, trueBB, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	if leftExpr, pattern, ok := s.directConditionPattern(expr); ok {
		leftType := s.conditionSubjectType(leftExpr)
		leftValue, _, err := s.emitExpr(leftExpr, leftType)
		if err != nil {
			return err
		}
		return s.emitConditionPatternTestAndBind(pattern, leftValue, leftType, leftExpr, trueBB, falseBB)
	}
	condValue, _, err := s.emitExpr(expr, s.g.namedType("bool"))
	if err != nil {
		return err
	}
	s.buildCondBrWithHint(condValue, trueBB, falseBB, hint)
	return nil
}
func (s *functionState) emitIf(stmt *ast.IfStmt) error {
	stmt = normalizeIf(stmt)
	if condScope, ok := s.createConditionBindingScope(stmt.Cond); ok {
		parentScope := s.scope
		s.scope = condScope
		thenBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("if.then"))
		mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("if.end"))
		var elseBB llvm.BlockRef
		if len(stmt.Else) > 0 {
			elseBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("if.else"))
			if err := s.emitConditionBranchWithBindings(stmt.Cond, thenBB, elseBB, stmt.Hint); err != nil {
				s.scope = parentScope
				return err
			}
		} else {
			if err := s.emitConditionBranchWithBindings(stmt.Cond, thenBB, mergeBB, stmt.Hint); err != nil {
				s.scope = parentScope
				return err
			}
		}

		llvm.PositionBuilderAtEnd(s.builder, thenBB)
		s.scope = condScope
		if err := s.bindConditionVariantViews(stmt.Cond); err != nil {
			s.scope = parentScope
			return err
		}
		if err := s.emitBlock(stmt.Then, true); err != nil {
			s.scope = parentScope
			return err
		}
		thenTerminated := s.currentBlockTerminated()
		if !thenTerminated {
			llvm.BuildBr(s.builder, mergeBB)
		}

		elseTerminated := false
		if len(stmt.Else) > 0 {
			llvm.PositionBuilderAtEnd(s.builder, elseBB)
			s.scope = parentScope
			if err := s.emitBlock(stmt.Else, true); err != nil {
				s.scope = parentScope
				return err
			}
			elseTerminated = s.currentBlockTerminated()
			if !elseTerminated {
				llvm.BuildBr(s.builder, mergeBB)
			}
		}

		llvm.PositionBuilderAtEnd(s.builder, mergeBB)
		s.scope = parentScope
		if len(stmt.Else) > 0 && thenTerminated && elseTerminated {
			llvm.BuildUnreachable(s.builder)
		}
		return nil
	}
	thenName := cString("if.then")
	defer llvm.Free(unsafe.Pointer(thenName))
	thenBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, thenName)

	mergeName := cString("if.end")
	defer llvm.Free(unsafe.Pointer(mergeName))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, mergeName)

	var elseBB llvm.BlockRef
	if len(stmt.Else) > 0 {
		elseName := cString("if.else")
		defer llvm.Free(unsafe.Pointer(elseName))
		elseBB = llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, elseName)
		if err := s.emitSimpleConditionBranch(stmt.Cond, thenBB, elseBB, stmt.Hint); err != nil {
			return err
		}
	} else {
		if err := s.emitSimpleConditionBranch(stmt.Cond, thenBB, mergeBB, stmt.Hint); err != nil {
			return err
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, thenBB)
	if err := s.bindConditionVariantViews(stmt.Cond); err != nil {
		return err
	}
	if err := s.emitBlock(stmt.Then, true); err != nil {
		return err
	}
	thenTerminated := s.currentBlockTerminated()
	if !thenTerminated {
		llvm.BuildBr(s.builder, mergeBB)
	}

	elseTerminated := false
	if len(stmt.Else) > 0 {
		llvm.PositionBuilderAtEnd(s.builder, elseBB)
		if err := s.emitBlock(stmt.Else, true); err != nil {
			return err
		}
		elseTerminated = s.currentBlockTerminated()
		if !elseTerminated {
			llvm.BuildBr(s.builder, mergeBB)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if len(stmt.Else) > 0 && thenTerminated && elseTerminated {
		llvm.BuildUnreachable(s.builder)
	}
	return nil
}
func (s *functionState) emitWhile(stmt *ast.WhileStmt) error {
	if condScope, ok := s.createConditionBindingScope(stmt.Cond); ok {
		parentScope := s.scope
		condBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("while.cond"))
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("while.body"))
		exitBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("while.end"))

		llvm.BuildBr(s.builder, condBB)
		llvm.PositionBuilderAtEnd(s.builder, condBB)
		s.scope = condScope
		if err := s.emitConditionBranchWithBindings(stmt.Cond, bodyBB, exitBB, stmt.Hint); err != nil {
			s.scope = parentScope
			return err
		}

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		s.scope = condScope
		s.pushLoopTargets(exitBB, condBB)
		if err := s.emitLoopBody(stmt.Body); err != nil {
			s.popLoopTargets()
			s.scope = parentScope
			return err
		}
		s.popLoopTargets()
		if !s.currentBlockTerminated() {
			llvm.BuildBr(s.builder, condBB)
		}

		llvm.PositionBuilderAtEnd(s.builder, exitBB)
		s.scope = parentScope
		return nil
	}
	condName := cString("while.cond")
	defer llvm.Free(unsafe.Pointer(condName))
	condBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, condName)

	bodyName := cString("while.body")
	defer llvm.Free(unsafe.Pointer(bodyName))
	bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, bodyName)

	exitName := cString("while.end")
	defer llvm.Free(unsafe.Pointer(exitName))
	exitBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, exitName)

	llvm.BuildBr(s.builder, condBB)
	llvm.PositionBuilderAtEnd(s.builder, condBB)
	condValue, _, err := s.emitExpr(stmt.Cond, s.g.namedType("bool"))
	if err != nil {
		return err
	}
	s.buildCondBrWithHint(condValue, bodyBB, exitBB, stmt.Hint)

	llvm.PositionBuilderAtEnd(s.builder, bodyBB)
	s.pushLoopTargets(exitBB, condBB)
	if err := s.emitLoopBody(stmt.Body); err != nil {
		s.popLoopTargets()
		return err
	}
	s.popLoopTargets()
	if !s.currentBlockTerminated() {
		llvm.BuildBr(s.builder, condBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, exitBB)
	return nil
}
func (s *functionState) emitForStmt(stmt *ast.ForStmt) error {
	for _, preReserve := range ast.EmittedPreReserveStmts(stmt) {
		if err := s.emitStmt(preReserve); err != nil {
			return err
		}
	}
	loopType := s.forLoopValueType(stmt)
	if loopType == nil {
		return fmt.Errorf("missing semantic type for for-loop")
	}
	startValue, _, err := s.emitExpr(stmt.Start, loopType)
	if err != nil {
		return err
	}
	inclusiveEnd, inclusive := forLoopInclusiveEnd(stmt)
	endExpr := stmt.End
	continueOp := stmt.Op
	if inclusive {
		// Compare against the written bound: `hi + 1` wraps when hi is the type's maximum.
		endExpr = inclusiveEnd
		continueOp = lexer.TOKEN_RANGE
	}
	endValue, _, err := s.emitExpr(endExpr, loopType)
	if err != nil {
		return err
	}
	stepValue, err := s.emitForLoopStepMagnitude(stmt, loopType)
	if err != nil {
		return err
	}
	loopLLVMType, err := s.g.lowerType(loopType)
	if err != nil {
		return err
	}
	boolType := llvm.Int1TypeInContext(s.g.context)
	zeroValue := llvm.ConstInt(loopLLVMType, 0, 0)

	var ascendingValue llvm.ValueRef
	switch stmt.Op {
	case lexer.TOKEN_RANGE:
		pred := llvm.IntPredicate(llvm.IntULE)
		if isSignedIntegerType(loopType) {
			pred = llvm.IntPredicate(llvm.IntSLE)
		}
		ascendingValue = llvm.BuildICmp(s.builder, pred, startValue, endValue, cStringFree("for.asc"))
	case lexer.TOKEN_RANGE_LT:
		ascendingValue = llvm.ConstInt(boolType, 1, 0)
	case lexer.TOKEN_RANGE_GT:
		ascendingValue = llvm.ConstInt(boolType, 0, 0)
	default:
		return fmt.Errorf("unsupported for-loop range operator %s", lexer.TokenName(stmt.Op))
	}
	hasStep := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), stepValue, zeroValue, cStringFree("for.step.nonzero"))

	currentAlloca, err := s.createEntryAlloca(stmt.Name+".for.cur", loopType)
	if err != nil {
		return err
	}
	llvm.BuildStore(s.builder, startValue, currentAlloca)
	loopVarAlloca, err := s.createEntryAlloca(stmt.Name, loopType)
	if err != nil {
		return err
	}

	condBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("for.cond"))
	bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("for.body"))
	stepBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("for.step"))
	exitBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("for.end"))

	outputs, err := s.hiddenRangeOutputs(stmt.Body)
	if err != nil {
		return err
	}
	llvm.BuildCondBr(s.builder, hasStep, condBB, exitBB)

	llvm.PositionBuilderAtEnd(s.builder, condBB)
	currentValue, err := s.loadValue(currentAlloca, loopType, stmt.Name+".for.cur")
	if err != nil {
		return err
	}
	ascendingCond, err := s.emitForLoopContinueCmp(continueOp, loopType, currentValue, endValue, true)
	if err != nil {
		return err
	}
	descendingCond, err := s.emitForLoopContinueCmp(continueOp, loopType, currentValue, endValue, false)
	if err != nil {
		return err
	}
	condValue := llvm.BuildSelect(s.builder, ascendingValue, ascendingCond, descendingCond, cStringFree("for.cond.select"))
	llvm.BuildCondBr(s.builder, condValue, bodyBB, exitBB)

	llvm.PositionBuilderAtEnd(s.builder, bodyBB)
	s.pushScope()
	s.defineBinding(stmt.Name, valueBinding{ptr: loopVarAlloca, typ: loopType})
	llvm.BuildStore(s.builder, currentValue, loopVarAlloca)
	s.pushLoopTargets(exitBB, stepBB)
	savedComprehensionAliasContext := s.comprehensionAliasContext
	s.comprehensionAliasContext = s.comprehensionAliasContextForLoop(stmt)
	outerOutputs := s.hiddenLoopOutputs
	s.hiddenLoopOutputs = outputs
	bodyErr := s.emitLoopBody(stmt.Body)
	s.hiddenLoopOutputs = outerOutputs
	s.comprehensionAliasContext = savedComprehensionAliasContext
	if bodyErr != nil {
		s.popLoopTargets()
		s.popScope()
		return bodyErr
	}
	s.popLoopTargets()
	s.popScope()
	if !s.currentBlockTerminated() {
		llvm.BuildBr(s.builder, stepBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, stepBB)
	if !s.currentBlockTerminated() {
		if stmt.Step != nil || inclusive {
			s.emitForLoopLeaveWhenStepPassesEnd(currentValue, endValue, stepValue, ascendingValue, exitBB)
		}
		nextAscending := llvm.BuildAdd(s.builder, currentValue, stepValue, cStringFree("for.next.asc"))
		nextDescending := llvm.BuildSub(s.builder, currentValue, stepValue, cStringFree("for.next.desc"))
		nextValue := llvm.BuildSelect(s.builder, ascendingValue, nextAscending, nextDescending, cStringFree("for.next"))
		llvm.BuildStore(s.builder, nextValue, currentAlloca)
		backedge := llvm.BuildBr(s.builder, condBB)
		if stmt.AutovecExpected {
			s.tagAutovecExpectedLoop(backedge, stmt.Position, stmt.AutovecReason)
		} else if stmt.Step == nil && s.userLoopVectorEligible(stmt.Body) {
			// A user range loop whose body is the clean element-wise store shape is expected to
			// vectorize too (docs/70); scalar fallback warns / errors under -Wperf unless the loop
			// sits inside a `can Scalar` grant (checked inside tagAutovecExpectedLoop).
			s.tagAutovecExpectedLoop(backedge, stmt.Position, "loop")
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, exitBB)
	return nil
}

// forLoopInclusiveEnd returns the written bound of an inclusive `lo ..= hi` loop. The parser
// lowers that loop to `lo ..< (hi + 1)` and gives the synthesized sum and its literal the
// position of the `..=` token, which no written `hi + 1` can share.
func forLoopInclusiveEnd(stmt *ast.ForStmt) (ast.Expr, bool) {
	if stmt.Op != lexer.TOKEN_RANGE_LT {
		return nil, false
	}
	sum, ok := stmt.End.(*ast.BinaryExpr)
	if !ok || sum.Op != lexer.TOKEN_PLUS {
		return nil, false
	}
	one, ok := sum.Right.(*ast.IntLit)
	if !ok || one.Value != "1" || one.Position != sum.Position {
		return nil, false
	}
	return sum.Left, true
}

// emitForLoopLeaveWhenStepPassesEnd leaves a stepped loop when the distance left to the
// bound is smaller than the step. Adding the step would then pass the bound, and in a
// narrow type it can wrap back into the range, so the loop would never end. An inclusive
// loop takes the same exit after its last value, which may be the type's maximum. The distance
// and the step magnitude are compared unsigned: both fit the type's unsigned range even
// when the signed magnitude does not (the magnitude of i8 -128 is 128).
func (s *functionState) emitForLoopLeaveWhenStepPassesEnd(currentValue, endValue, stepValue, ascendingValue llvm.ValueRef, exitBB llvm.BlockRef) {
	leftAscending := llvm.BuildSub(s.builder, endValue, currentValue, cStringFree("for.left.asc"))
	leftDescending := llvm.BuildSub(s.builder, currentValue, endValue, cStringFree("for.left.desc"))
	left := llvm.BuildSelect(s.builder, ascendingValue, leftAscending, leftDescending, cStringFree("for.left"))
	stepFits := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntUGE), left, stepValue, cStringFree("for.step.fits"))
	advanceBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("for.advance"))
	llvm.BuildCondBr(s.builder, stepFits, advanceBB, exitBB)
	llvm.PositionBuilderAtEnd(s.builder, advanceBB)
}

func (s *functionState) forLoopValueType(stmt *ast.ForStmt) semantic.Type {
	if stmt == nil {
		return nil
	}
	// An inclusive loop's synthesized `hi + 1` may have been built after analysis and carry no
	// type of its own; the written bound has the same one.
	end := stmt.End
	if written, inclusive := forLoopInclusiveEnd(stmt); inclusive {
		end = written
	}
	loopType := semantic.CommonNumericType(s.exprType(stmt.Start), s.exprType(end))
	if stmt.Step != nil {
		loopType = semantic.CommonNumericType(loopType, s.exprType(stmt.Step))
	}
	return loopType
}
func (s *functionState) emitForLoopStepMagnitude(stmt *ast.ForStmt, loopType semantic.Type) (llvm.ValueRef, error) {
	loopLLVMType, err := s.g.lowerType(loopType)
	if err != nil {
		return nil, err
	}
	if stmt.Step == nil {
		return llvm.ConstInt(loopLLVMType, 1, 0), nil
	}
	rawStep, _, err := s.emitExpr(stmt.Step, loopType)
	if err != nil {
		return nil, err
	}
	if !isSignedIntegerType(loopType) {
		return rawStep, nil
	}
	zeroValue := llvm.ConstInt(loopLLVMType, 0, 0)
	isNegative := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntSLT), rawStep, zeroValue, cStringFree("for.step.neg"))
	negated := llvm.BuildNeg(s.builder, rawStep, cStringFree("for.step.abs.neg"))
	return llvm.BuildSelect(s.builder, isNegative, negated, rawStep, cStringFree("for.step.abs")), nil
}
func (s *functionState) emitForLoopContinueCmp(op lexer.TokenKind, loopType semantic.Type, currentValue, endValue llvm.ValueRef, ascending bool) (llvm.ValueRef, error) {
	var pred llvm.IntPredicate
	signed := isSignedIntegerType(loopType)
	switch op {
	case lexer.TOKEN_RANGE:
		if ascending {
			if signed {
				pred = llvm.IntPredicate(llvm.IntSLE)
			} else {
				pred = llvm.IntPredicate(llvm.IntULE)
			}
		} else {
			if signed {
				pred = llvm.IntPredicate(llvm.IntSGE)
			} else {
				pred = llvm.IntPredicate(llvm.IntUGE)
			}
		}
	case lexer.TOKEN_RANGE_LT:
		if signed {
			pred = llvm.IntPredicate(llvm.IntSLT)
		} else {
			pred = llvm.IntPredicate(llvm.IntULT)
		}
	case lexer.TOKEN_RANGE_GT:
		if signed {
			pred = llvm.IntPredicate(llvm.IntSGT)
		} else {
			pred = llvm.IntPredicate(llvm.IntUGT)
		}
	default:
		return nil, fmt.Errorf("unsupported for-loop range operator %s", lexer.TokenName(op))
	}
	return llvm.BuildICmp(s.builder, pred, currentValue, endValue, cStringFree("for.cmp")), nil
}
