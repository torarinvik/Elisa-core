package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A name a pattern binds takes part of the examined value: `match made(): Some(rows): rows`
// yields what made built. This file lists the values an expression can yield through such names
// and through the locals its own blocks declare, for the analyses that ask which region holds
// the result's storage.

// yieldedValues lists the operands whose storage value can yield: those it forwards whole
// (regionPolyForwardedValues), the examined value whose part a bound name yields, and the
// initializers of the block locals it yields. An initializer says where a mutable local
// started, not where it grew, so those are listed only on request.
func yieldedValues(value ast.Expr, withMutableLocals bool) []ast.Expr {
	value = unwrapParenForRegionPoly(value)
	values := regionPolyForwardedValues(value)
	switch e := value.(type) {
	case *ast.TernaryExpr:
		visitConditionBindings(e.Cond, func(names []string, examined ast.Expr) {
			values = append(values, armYieldedValues(nil, e.Value, names, examined, withMutableLocals)...)
			values = append(values, armYieldedValues(nil, e.Alt, names, examined, withMutableLocals)...)
		})
	case *ast.ExprBlock:
		values = append(values, armYieldedValues(e.Stmts, e.Value, nil, nil, withMutableLocals)...)
	case *ast.MatchExpr, *ast.CatchExpr:
		visitValueArms(e, func(names []string, examined ast.Expr, body []ast.Stmt) {
			values = append(values, armYieldedValues(body, matchArmTailExpr(body), names, examined, withMutableLocals)...)
		})
	}
	return values
}

// armYieldedValues lists what tail, the value of an arm or block with the given body, yields
// beyond itself: examined when it yields one of the names bound to a part of it, and the
// initializers of the body's locals it yields, directly or through one another.
func armYieldedValues(body []ast.Stmt, tail ast.Expr, names []string, examined ast.Expr, withMutableLocals bool) []ast.Expr {
	if tail == nil {
		return nil
	}
	yielded := map[string]bool{}
	collectYieldedNames(tail, yielded)
	var values []ast.Expr
	for index := len(body) - 1; index >= 0; index-- {
		var source ast.Expr
		switch statement := body[index].(type) {
		case *ast.VarDeclStmt:
			if yielded[statement.Name] && (withMutableLocals || !statement.Mutable) {
				source = statement.Value
			}
		case *ast.AssignStmt:
			if root := rootIdentExpr(statement.Target); withMutableLocals && root != nil && yielded[root.Name] {
				source = statement.Value
			}
		}
		if source != nil {
			values = append(values, source)
			collectYieldedNames(source, yielded)
		}
	}
	for _, name := range names {
		if yielded[name] {
			return append(values, examined)
		}
	}
	return values
}

// collectYieldedNames records the names whose value, or a part of it, value can yield.
func collectYieldedNames(value ast.Expr, names map[string]bool) {
	value = unwrapParenForRegionPoly(value)
	if root := rootIdentExpr(value); root != nil {
		names[root.Name] = true
		return
	}
	for _, forwarded := range regionPolyForwardedValues(value) {
		if forwarded != nil {
			collectYieldedNames(forwarded, names)
		}
	}
}

// visitValueArms calls visit for every arm of a match or catch expression with the names the
// arm binds and the value they take a part of.
func visitValueArms(value ast.Expr, visit func(names []string, examined ast.Expr, body []ast.Stmt)) {
	switch e := value.(type) {
	case *ast.MatchExpr:
		for _, arm := range e.Arms {
			visit(patternBoundNames(arm.Pattern), e.Value, arm.Body)
		}
	case *ast.CatchExpr:
		visit([]string{e.Success.Name}, e.Value, e.Success.Body)
		for _, arm := range e.Arms {
			names := arm.Payload
			if arm.ErrorBinding {
				names = []string{arm.Name}
			}
			visit(names, e.Value, arm.Body)
		}
	}
}

// visitConditionBindings calls visit for every `value is pattern` test in condition with the
// names the pattern binds and the value they take a part of.
func visitConditionBindings(condition ast.Expr, visit func(names []string, examined ast.Expr)) {
	test, ok := unwrapParenForRegionPoly(condition).(*ast.BinaryExpr)
	if !ok {
		return
	}
	if test.Op != lexer.TOKEN_IS {
		visitConditionBindings(test.Left, visit)
		visitConditionBindings(test.Right, visit)
		return
	}
	switch pattern := unwrapParenForRegionPoly(test.Right).(type) {
	case *ast.Ident:
		visit([]string{pattern.Name}, test.Left)
	case *ast.VariantTestExpr:
		if pattern.Pattern != nil {
			visit(patternBoundNames(pattern.Pattern), test.Left)
		}
	case *ast.StructTestExpr:
		if pattern.Pattern != nil {
			visit(patternBoundNames(pattern.Pattern), test.Left)
		}
	}
}

// patternBoundNames lists the names a match pattern binds. The alternatives of an or-pattern
// bind the same names.
func patternBoundNames(pattern ast.MatchPattern) []string {
	var names []string
	if alternatives, ok := pattern.(*ast.MatchOrPattern); ok {
		if len(alternatives.Options) != 0 {
			names = patternBoundNames(alternatives.Options[0])
		}
		return names
	}
	for _, binder := range returnBorrowMatchPatternBinders(pattern, nil) {
		names = append(names, binder.name)
	}
	return names
}
