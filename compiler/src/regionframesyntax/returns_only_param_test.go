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

// A local that only ever holds the parameter's storage is returned in its place: declared from
// a call that threads the parameter, then reassigned from calls that thread the local.
func TestReturnsOnlyParamThroughCarrierLocal(t *testing.T) {
	buffer := &ast.BuiltinTypeExpr{Name: "darray", Region: "buffer"}
	functions := map[string]*ast.FuncDecl{
		"grow": {Params: []ast.ParamDecl{{Type: buffer}}, ReturnType: buffer},
	}
	threads := func(value ast.Expr, name string) bool {
		return ThreadsReturnedContainer(value, name, functions)
	}
	grow := func(name string) ast.Expr {
		return &ast.CallExpr{Func: &ast.Ident{Name: "grow"}, Args: []ast.Expr{&ast.Ident{Name: name}}}
	}
	returned := func(name string) ast.Stmt { return &ast.ReturnStmt{Value: &ast.Ident{Name: name}} }
	assigned := func(name string, value ast.Expr) ast.Stmt {
		return &ast.AssignStmt{Target: &ast.Ident{Name: name}, Value: value}
	}
	carried := []ast.Stmt{
		&ast.VarDeclStmt{Name: "grown", Value: grow("input")},
		assigned("grown", grow("grown")),
		returned("grown"),
	}
	if !ReturnsOnlyParam(carried, "input", threads) {
		t.Fatal("a local built from the parameter and grown through calls carries it")
	}
	if !CarrierThreadsParam(carried, "input", threads) {
		t.Fatal("the carrier is handed to a callee that needs a region")
	}
	accumulator := []ast.Stmt{&ast.ReturnStmt{Value: &ast.ExprBlock{
		Stmts: []ast.Stmt{&ast.VarDeclStmt{Name: "grown", Value: grow("input")}},
		Value: &ast.Ident{Name: "grown"},
	}}}
	if !ReturnsOnlyParam(accumulator, "input", threads) {
		t.Fatal("a loop accumulator declared from the parameter carries it")
	}
	mixed := []ast.Stmt{
		&ast.VarDeclStmt{Name: "grown", Value: grow("input")},
		assigned("grown", &ast.Ident{Name: "elsewhere"}),
		returned("grown"),
	}
	if ReturnsOnlyParam(mixed, "input", threads) {
		t.Fatal("a local that also takes another value does not carry the parameter")
	}
	closed := []ast.Stmt{
		&ast.VarDeclStmt{Name: "grown", Value: grow("grown")},
		returned("grown"),
	}
	if ReturnsOnlyParam(closed, "input", threads) {
		t.Fatal("a local defined only from itself carries nothing")
	}
	empty := []ast.Stmt{&ast.VarDeclStmt{Name: "grown"}, assigned("grown", grow("input")), returned("grown")}
	if ReturnsOnlyParam(empty, "input", threads) {
		t.Fatal("a local declared without a value may be read before it carries the parameter")
	}
}
