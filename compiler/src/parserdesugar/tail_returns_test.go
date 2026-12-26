package parserdesugar

import (
	"elisacore/src/ast"
	"testing"
)

func TestNormalizeFunctionTailReturns(t *testing.T) {
	expr := &ast.Ident{Name: "x"}
	original := []ast.Stmt{&ast.ExprStmt{Expr: expr}}
	got := NormalizeFunctionTailReturns(original, &ast.NamedType{Name: "i64"})
	if ret, ok := got[0].(*ast.ReturnStmt); !ok || ret.Value != expr {
		t.Fatal("value tail was not returned")
	}
	if _, ok := original[0].(*ast.ExprStmt); !ok {
		t.Fatal("mutated original body")
	}
	if _, ok := NormalizeFunctionTailReturns(original, &ast.NamedType{Name: "void"})[0].(*ast.ExprStmt); !ok {
		t.Fatal("rewrote void tail")
	}
	voidFallible := &ast.ErrorUnionTypeExpr{Value: &ast.NamedType{Name: "void"}, Errors: &ast.NamedType{Name: "Fault"}}
	if _, ok := NormalizeFunctionTailReturns(original, voidFallible)[0].(*ast.ExprStmt); !ok {
		t.Fatal("rewrote the tail of a void error[...] function")
	}
	valueFallible := &ast.ErrorUnionTypeExpr{Value: &ast.NamedType{Name: "i64"}, Errors: &ast.NamedType{Name: "Fault"}}
	if _, ok := NormalizeFunctionTailReturns(original, valueFallible)[0].(*ast.ReturnStmt); !ok {
		t.Fatal("did not return the tail of an i64 error[...] function")
	}
	panicCall := &ast.ExprStmt{Expr: &ast.CallExpr{Func: &ast.Ident{Name: "panic"}}}
	if got := NormalizeFunctionTailReturns([]ast.Stmt{panicCall}, &ast.NamedType{Name: "i64"}); got[0] != panicCall {
		t.Fatal("rewrote panic")
	}
	raiseStatement := &ast.ExprStmt{Expr: &ast.RaiseExpr{Error: &ast.Ident{Name: "Fault"}}}
	if got := NormalizeFunctionTailReturns([]ast.Stmt{raiseStatement}, &ast.NamedType{Name: "i64"}); got[0] != raiseStatement {
		t.Fatal("rewrote a raise statement into a return")
	}
}

// A final catch passes the return into its arms, as a final match does, and keeps an arm
// that already returns as it is.
func TestNormalizeFunctionTailReturnsInCatchArms(t *testing.T) {
	successValue := &ast.Ident{Name: "value"}
	alreadyReturns := &ast.ReturnStmt{Value: &ast.Ident{Name: "zero"}}
	catch := &ast.CatchExpr{
		Value:   &ast.CallExpr{Func: &ast.Ident{Name: "load"}},
		Success: ast.CatchArm{Name: "value", Body: []ast.Stmt{&ast.ExprStmt{Expr: successValue}}},
		Arms:    []ast.CatchArm{{Name: "fault", ErrorBinding: true, Body: []ast.Stmt{alreadyReturns}}},
	}
	original := []ast.Stmt{&ast.ExprStmt{Expr: catch}}
	got := NormalizeFunctionTailReturns(original, &ast.NamedType{Name: "i64"})
	statement, ok := got[0].(*ast.ExprStmt)
	if !ok {
		t.Fatalf("a final catch became %T, want it to stay a catch statement", got[0])
	}
	normalized, ok := statement.Expr.(*ast.CatchExpr)
	if !ok {
		t.Fatalf("a final catch statement holds %T", statement.Expr)
	}
	if ret, ok := normalized.Success.Body[0].(*ast.ReturnStmt); !ok || ret.Value != successValue {
		t.Fatal("the success arm's value was not returned")
	}
	if normalized.Arms[0].Body[0] != alreadyReturns {
		t.Fatal("an arm that already returns was rewritten")
	}
	if _, ok := catch.Success.Body[0].(*ast.ExprStmt); !ok {
		t.Fatal("mutated the original catch")
	}
}

// A final static if passes the return into every branch, whichever the condition selects.
func TestNormalizeFunctionTailReturnsInStaticIfBranches(t *testing.T) {
	value := func(name string) []ast.Stmt { return []ast.Stmt{&ast.ExprStmt{Expr: &ast.Ident{Name: name}}} }
	original := &ast.StaticIfStmt{Then: value("first"), Elifs: []ast.StaticElifClause{{Body: value("second")}}, Else: value("third")}
	got := NormalizeFunctionTailReturns([]ast.Stmt{original}, &ast.NamedType{Name: "i64"})
	normalized, ok := got[0].(*ast.StaticIfStmt)
	if !ok {
		t.Fatalf("a final static if became %T", got[0])
	}
	for i, branch := range normalized.Branches() {
		if _, ok := branch[0].(*ast.ReturnStmt); !ok {
			t.Fatalf("branch %d ends in %T, want a return", i, branch[0])
		}
	}
	for _, branch := range original.Branches() {
		if _, ok := branch[0].(*ast.ExprStmt); !ok {
			t.Fatal("mutated the original static if")
		}
	}
}
