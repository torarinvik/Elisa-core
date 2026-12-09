package regionframesyntax

import (
	"testing"

	"elisacore/src/ast"
)

func TestReturnsOnlyParamThroughBlockValue(t *testing.T) {
	block := func(stmts []ast.Stmt, value string) []ast.Stmt {
		return []ast.Stmt{&ast.ReturnStmt{Value: &ast.ExprBlock{Stmts: stmts, Value: &ast.Ident{Name: value}}}}
	}
	if !ReturnsOnlyParam(block(nil, "found"), "found", nil) {
		t.Fatal("a returned block that ends in the parameter yields the parameter")
	}
	if ReturnsOnlyParam(block(nil, "other"), "found", nil) {
		t.Fatal("a returned block that ends in another name does not yield the parameter")
	}
	shadow := []ast.Stmt{&ast.VarDeclStmt{Name: "found"}}
	if ReturnsOnlyParam(block(shadow, "found"), "found", nil) {
		t.Fatal("a block that declares a local of the parameter's name yields that local")
	}
}
