package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

func (a *Analyzer) guardIsReadOnly(expr ast.Expr) bool {
	if sideEffectFreeExpr(expr, 0) || a.effectFreeRead(expr, 0) {
		return true
	}
	gate := &sviewFrameGate{
		a: a, typeScope: a.currentScope, ghostCalls: true,
		rebindable: map[string]bool{}, types: map[string]Type{},
	}
	return gate.expr(expr, 0)
}

// A branch observes the state after evaluating its guard. In a
// short-circuit guard that may write, the right-hand operand can
// invalidate facts read by the left-hand operand.
func (a *Analyzer) forCurrentGuardFacts(cond ast.Expr, truthy bool, record func(ast.Expr, bool)) bool {
	cond = stripOptimizationParens(cond)
	if negation, ok := cond.(*ast.UnaryExpr); ok && negation.Op == lexer.TOKEN_NOT && negation.LoweredCall == nil {
		return a.forCurrentGuardFacts(negation.Operand, !truthy, record)
	}
	if logical, ok := cond.(*ast.BinaryExpr); ok && logical.LoweredCall == nil &&
		(logical.Op == lexer.TOKEN_AND || logical.Op == lexer.TOKEN_OR) &&
		!a.guardIsReadOnly(logical) {
		bothEvaluated := truthy == (logical.Op == lexer.TOKEN_AND)
		if bothEvaluated {
			if a.guardIsReadOnly(logical.Right) {
				a.forCurrentGuardFacts(logical.Left, truthy, record)
			}
			a.forCurrentGuardFacts(logical.Right, truthy, record)
		}
		return false
	}
	record(cond, truthy)
	return true
}

func (a *Analyzer) recordSMTGuardFacts(scope *Scope, cond ast.Expr, truthy bool) {
	if a.forCurrentGuardFacts(cond, truthy, func(current ast.Expr, outcome bool) {
		a.recordSMTAssertFactInScope(scope, a.conditionFact(current, outcome))
	}) {
		return
	}
	// Immutable headers observed before an opaque operand still describe
	// the same view after the guard.
	guard := a.conditionFact(cond, truthy)
	deps := smtFactDeps(guard)
	a.recordFalseGuardHeaderFacts(scope, guard, a.smtFactPinsWithDeps(scope, guard, deps))
}

// conditionFact is smtFactExprForCondition with the analyzer's types at hand: an element read
// of a built-in container has no effect, so a false disjunction that contains one still
// splits into one fact per operand.
func (a *Analyzer) conditionFact(expr ast.Expr, truthy bool) ast.Expr {
	return smtFactExprForConditionWhere(expr, truthy, func(operand ast.Expr) bool { return a.effectFreeRead(operand, 0) })
}

// effectFreeRead extends sideEffectFreeExpr over comparisons and arithmetic whose operands
// index or slice an array, dynamic array or view. Such a read may panic, and then nothing
// follows it; it never changes what another operand reads.
func (a *Analyzer) effectFreeRead(expr ast.Expr, depth int) bool {
	if expr == nil || depth > 64 {
		return false
	}
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return a.effectFreeRead(n.Inner, depth+1)
	case *ast.UnaryExpr:
		return n.LoweredCall == nil && a.effectFreeRead(n.Operand, depth+1)
	case *ast.BinaryExpr:
		return n.LoweredCall == nil && a.effectFreeRead(n.Left, depth+1) && a.effectFreeRead(n.Right, depth+1)
	case *ast.CastExpr:
		return a.effectFreeRead(n.Operand, depth+1)
	case *ast.FieldExpr:
		return !n.Safe && a.effectFreeRead(n.Object, depth+1)
	case *ast.IndexExpr:
		if n.Index2 != nil || n.Fallback != nil || n.AsSpecialize != nil || n.AsOverlayCall != nil || n.AsBuiltinDictGet != nil {
			return false
		}
		switch stripRefForBounds(a.exprType(n.Object)).(type) {
		case *ArrayType, *DArrayType, *ViewType:
			return a.effectFreeRead(n.Object, depth+1) && a.effectFreeRead(n.Index, depth+1)
		}
		return false
	case *ast.SliceExpr:
		switch stripRefForBounds(a.exprType(n.Object)).(type) {
		case *ArrayType, *DArrayType, *ViewType:
			return a.effectFreeRead(n.Object, depth+1) &&
				(n.Start == nil || a.effectFreeRead(n.Start, depth+1)) && (n.End == nil || a.effectFreeRead(n.End, depth+1))
		}
		return false
	}
	return sideEffectFreeExpr(expr, depth)
}
