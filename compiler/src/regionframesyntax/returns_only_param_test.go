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

func TestReturnedContainerChainFollowsOnlyMatchingRegions(t *testing.T) {
	buffer := &ast.BuiltinTypeExpr{Name: "darray", Region: "buffer"}
	other := &ast.BuiltinTypeExpr{Name: "darray", Region: "other"}
	functions := map[string]*ast.FuncDecl{
		"choose": {Params: []ast.ParamDecl{{Type: buffer}, {Type: other}}, ReturnType: buffer},
	}
	choose := func(first, second ast.Expr) ast.Expr {
		return &ast.CallExpr{Func: &ast.Ident{Name: "choose"}, Args: []ast.Expr{first, second}}
	}
	input, local := &ast.Ident{Name: "input"}, &ast.Ident{Name: "local"}
	if !ThreadsReturnedContainer(choose(choose(input, local), local), "input", functions) {
		t.Fatal("matching regions should preserve the input through both calls")
	}
	if ThreadsReturnedContainer(choose(choose(local, input), local), "input", functions) {
		t.Fatal("the inner call returns another region")
	}
	if ThreadsReturnedContainer(choose(local, choose(input, local)), "input", functions) {
		t.Fatal("the outer call returns another region")
	}
}
