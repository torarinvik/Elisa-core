package semantic

import "elisacore/src/ast"

// Whether a function body writes a by-value parameter, the last condition for threading it
// (see value_threading_functions.go). A body that only reads the parameter is an identity
// function and stays an ordinary by-value function.

func valueThreadBodyWrites(stmts []ast.Stmt, name string) bool {
	for _, stmt := range stmts {
		if valueThreadStatementWrites(stmt, name) {
			return true
		}
	}
	return false
}

func valueThreadStatementWrites(stmt ast.Stmt, name string) bool {
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		return valueThreadPlaceRoot(s.Target) == name || valueThreadExpressionWrites(s.Value, name)
	case *ast.AugAssignStmt:
		return valueThreadPlaceRoot(s.Target) == name || valueThreadExpressionWrites(s.Value, name)
	case *ast.TupleBindStmt:
		for _, target := range s.Names {
			if target.Name == name {
				return true
			}
		}
		return valueThreadExpressionWrites(s.Value, name)
	case *ast.ExprStmt:
		// A statement-position method call on the parameter is there for its effect on it.
		if call, ok := s.Expr.(*ast.CallExpr); ok {
			if field, ok := call.Func.(*ast.FieldExpr); ok && valueThreadPlaceRoot(field.Object) == name {
				return true
			}
		}
		return valueThreadExpressionWrites(s.Expr, name)
	case *ast.VarDeclStmt:
		return valueThreadExpressionWrites(s.Value, name)
	case *ast.DiscardStmt:
		return valueThreadExpressionWrites(s.Value, name)
	case *ast.ReturnStmt:
		return s.Value != nil && valueThreadExpressionWrites(s.Value, name)
	case *ast.IfStmt:
		if valueThreadExpressionWrites(s.Cond, name) {
			return true
		}
		for _, elif := range s.Elifs {
			if valueThreadExpressionWrites(elif.Cond, name) {
				return true
			}
		}
		for _, body := range valueThreadIfBodies(s) {
			if valueThreadBodyWrites(body, name) {
				return true
			}
		}
		return false
	case *ast.WhileStmt:
		return valueThreadExpressionWrites(s.Cond, name) || valueThreadBodyWrites(s.Body, name)
	case *ast.IterForStmt:
		return valueThreadExpressionWrites(s.Source, name) || valueThreadBodyWrites(s.Body, name)
	case *ast.MatchStmt:
		if valueThreadExpressionWrites(s.Value, name) {
			return true
		}
		for _, arm := range s.Arms {
			if valueThreadBodyWrites(arm.Body, name) {
				return true
			}
		}
		return false
	}
	if body, ok := valueThreadNestedBody(stmt); ok {
		return valueThreadBodyWrites(body, name)
	}
	return false
}

// valueThreadExpressionWrites reports a `&name...` argument anywhere in expr, a mutating
// container method called on name, or a statement inside a value block that writes it.
func valueThreadExpressionWrites(expr ast.Expr, name string) bool {
	switch e := expr.(type) {
	case *ast.AddrOfExpr:
		return valueThreadPlaceRoot(e.Operand) == name || valueThreadExpressionWrites(e.Operand, name)
	case *ast.UnaryExpr:
		return valueThreadExpressionWrites(e.Operand, name)
	case *ast.CastExpr:
		return valueThreadExpressionWrites(e.Operand, name)
	case *ast.CallExpr:
		if field, ok := e.Func.(*ast.FieldExpr); ok && valueThreadPlaceRoot(field.Object) == name && valueThreadMutatingMethods[field.Field] {
			return true
		}
		if valueThreadExpressionWrites(e.Func, name) {
			return true
		}
		for _, arg := range e.Args {
			if valueThreadExpressionWrites(arg, name) {
				return true
			}
		}
		return false
	case *ast.FieldExpr:
		return valueThreadExpressionWrites(e.Object, name)
	case *ast.ParenExpr:
		return valueThreadExpressionWrites(e.Inner, name)
	case *ast.BinaryExpr:
		return valueThreadExpressionWrites(e.Left, name) || valueThreadExpressionWrites(e.Right, name)
	case *ast.TernaryExpr:
		return valueThreadExpressionWrites(e.Cond, name) || valueThreadExpressionWrites(e.Value, name) || valueThreadExpressionWrites(e.Alt, name)
	case *ast.ExprBlock:
		return valueThreadBodyWrites(e.Stmts, name) || valueThreadExpressionWrites(e.Value, name)
	}
	return false
}
