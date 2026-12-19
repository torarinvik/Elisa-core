package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

func (a *Analyzer) guardIsReadOnly(expr ast.Expr) bool {
	if sideEffectFreeExpr(expr, 0) {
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
		a.recordSMTAssertFactInScope(scope, smtFactExprForCondition(current, outcome))
	}) {
		return
	}
	// Immutable headers observed before an opaque operand still describe
	// the same view after the guard.
	guard := smtFactExprForCondition(cond, truthy)
	deps := smtFactDeps(guard)
	a.recordFalseGuardHeaderFacts(scope, guard, a.smtFactPinsWithDeps(scope, guard, deps))
}
