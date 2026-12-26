package parserdesugar

import (
	"elisacore/src/ast"
)

// normalizeFunctionTailReturns gives block-bodied value functions the same tail
// semantics as an explicit return.  A final expression in the function body is
// a return value; a final if/static if/match/catch inherits that meaning in each branch/arm, and a
// final permission-only `can` block (which runs its body once, in place) in its tail.
// Loops and other nested blocks deliberately do not inherit it: an expression
// inside a loop is not proof that the function returns after the loop.
//
// This is a parser normalization rather than a backend fallback.  Keeping the
// AST on the explicit ReturnStmt path makes typing, postconditions, ownership,
// and cleanup identical for both spellings.
func NormalizeFunctionTailReturns(body []ast.Stmt, returnType ast.TypeExpr) []ast.Stmt {
	if functionReturnTypeIsVoid(returnType) || len(body) == 0 {
		return body
	}
	normalized := append([]ast.Stmt(nil), body...)
	normalized[len(normalized)-1] = normalizeFunctionTailStatement(normalized[len(normalized)-1])
	return normalized
}

// A function returns no value when its return type is void, including a fallible
// `void error[E]`: its error travels by raise, not by a tail expression.
func functionReturnTypeIsVoid(returnType ast.TypeExpr) bool {
	if returnType == nil {
		return true
	}
	if union, ok := returnType.(*ast.ErrorUnionTypeExpr); ok && union != nil {
		return functionReturnTypeIsVoid(union.Value)
	}
	named, ok := returnType.(*ast.NamedType)
	return ok && named.Name == "void"
}

func normalizeFunctionTailReturnsInBlock(body []ast.Stmt) []ast.Stmt {
	if len(body) == 0 {
		return body
	}
	normalized := append([]ast.Stmt(nil), body...)
	normalized[len(normalized)-1] = normalizeFunctionTailStatement(normalized[len(normalized)-1])
	return normalized
}

func normalizeFunctionTailStatement(statement ast.Stmt) ast.Stmt {
	switch node := statement.(type) {
	case *ast.ExprStmt:
		if node == nil || node.Expr == nil {
			return statement
		}
		if isNonReturningFunctionTailCall(node.Expr) {
			return statement
		}
		if catch, ok := node.Expr.(*ast.CatchExpr); ok && catch != nil {
			// A catch chooses among arms like a match, so each arm's tail is the
			// function's tail. Wrapping the whole catch in a return also wrapped arms
			// that already return.
			return &ast.ExprStmt{Position: node.Position, Expr: normalizeCatchTailReturns(catch)}
		}
		return &ast.ReturnStmt{Position: node.Position, Value: node.Expr}
	case *ast.IfStmt:
		if node == nil {
			return statement
		}
		copy := *node
		copy.Then = normalizeFunctionTailReturnsInBlock(node.Then)
		copy.Elifs = append([]ast.ElifClause(nil), node.Elifs...)
		for index := range copy.Elifs {
			copy.Elifs[index].Body = normalizeFunctionTailReturnsInBlock(copy.Elifs[index].Body)
		}
		copy.Else = normalizeFunctionTailReturnsInBlock(node.Else)
		return &copy
	case *ast.StaticIfStmt:
		// Without a `static else` it is no end of the function, whichever branch the target takes:
		// otherwise the function would build on one system and not on another.
		if node == nil || len(node.Else) == 0 {
			return statement
		}
		copy := *node
		copy.Then = normalizeFunctionTailReturnsInBlock(node.Then)
		copy.Elifs = append([]ast.StaticElifClause(nil), node.Elifs...)
		for index := range copy.Elifs {
			copy.Elifs[index].Body = normalizeFunctionTailReturnsInBlock(copy.Elifs[index].Body)
		}
		copy.Else = normalizeFunctionTailReturnsInBlock(node.Else)
		return &copy
	case *ast.MatchStmt:
		if node == nil {
			return statement
		}
		copy := *node
		copy.Arms = append([]ast.MatchArm(nil), node.Arms...)
		for index := range copy.Arms {
			copy.Arms[index].Body = normalizeFunctionTailReturnsInBlock(copy.Arms[index].Body)
		}
		return &copy
	case *ast.CanStmt:
		// A handler block or an `as` binding changes what the body's value means; only a plain
		// permission grant is transparent.
		if node == nil || node.HandlerName != "" || len(node.HandlerArgs) != 0 || node.As != "" {
			return statement
		}
		copy := *node
		copy.Body = normalizeFunctionTailReturnsInBlock(node.Body)
		return &copy
	default:
		return statement
	}
}

// A copy of catch whose success arm and error arms end in the function's tail return.
func normalizeCatchTailReturns(catch *ast.CatchExpr) *ast.CatchExpr {
	copy := *catch
	copy.Success.Body = normalizeFunctionTailReturnsInBlock(catch.Success.Body)
	copy.Arms = append([]ast.CatchArm(nil), catch.Arms...)
	for index := range copy.Arms {
		copy.Arms[index].Body = normalizeFunctionTailReturnsInBlock(copy.Arms[index].Body)
	}
	return &copy
}

// A `raise` statement parses to a RaiseExpr, not a call, so it is matched by node kind;
// the name test below covers the call spellings of panic and error.
func isNonReturningFunctionTailCall(expr ast.Expr) bool {
	if _, ok := expr.(*ast.RaiseExpr); ok {
		return true
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || call == nil {
		return false
	}
	callee, ok := call.Func.(*ast.Ident)
	return ok && (callee.Name == "raise" || callee.Name == "panic" || callee.Name == "error")
}
