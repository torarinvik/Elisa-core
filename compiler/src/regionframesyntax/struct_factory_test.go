package regionframesyntax

import (
	"elisacore/src/ast"
	"testing"
)

func TestStructFactoryChecksFreshnessWithoutAutoRegion(t *testing.T) {
	decl := &ast.VarDeclStmt{Name: "out", Value: &ast.StructLitExpr{}}
	ret := &ast.ReturnStmt{Value: &ast.Ident{Name: "out"}}
	fn := &ast.FuncDecl{Body: []ast.Stmt{decl, ret}}
	unwrap := func(e ast.Expr) ast.Expr { return e }
	auto := func(r *ast.RegionStmt) bool { return r.Name == "auto" }
	fresh := false
	check := func() bool {
		return BuildsAndReturnsLocalStruct(fn, unwrap, auto, func(_ []ast.Stmt, names map[string]bool) bool { return fresh && names["out"] })
	}
	if check() {
		t.Fatal("nonfresh fields must decline inference")
	}
	fresh = true
	if !check() {
		t.Fatal("fresh returned struct should qualify")
	}
	fn.Body = []ast.Stmt{&ast.RegionStmt{Name: "auto", Body: []ast.Stmt{decl, ret}}}
	fresh = false
	if !check() {
		t.Fatal("auto-region factory should qualify without the no-region fallback")
	}
	fn.Body = []ast.Stmt{&ast.RegionStmt{Name: "explicit", Body: []ast.Stmt{decl, ret}}}
	if check() {
		t.Fatal("explicit region must not be inferred as auto")
	}
}

// `rows: T = for x in xs |rows: mutable T = T{}| -> rows:` parses to a block that declares the
// accumulator from a struct literal, runs the loop and yields the accumulator. The local bound to
// that block is a constructed struct, so a function returning it is a struct factory; otherwise
// its pushes grow into a function-local auto region that is freed on return.
func TestStructFactoryFollowsLoopHeaderAccumulator(t *testing.T) {
	accumulator := &ast.VarDeclStmt{Name: "accumulated", Mutable: true, Value: &ast.StructLitExpr{}}
	loop := &ast.IterForStmt{}
	block := &ast.ExprBlock{Stmts: []ast.Stmt{accumulator, loop}, Value: &ast.Ident{Name: "accumulated"}}
	// The parser wraps the accumulator block in an outer block that yields it.
	bound := &ast.VarDeclStmt{Name: "rows", Value: &ast.ExprBlock{Value: block}}
	ret := &ast.ReturnStmt{Value: &ast.Ident{Name: "rows"}}
	fn := &ast.FuncDecl{Body: []ast.Stmt{&ast.RegionStmt{Name: "auto", Body: []ast.Stmt{bound, ret}}}}
	unwrap := func(e ast.Expr) ast.Expr { return e }
	auto := func(r *ast.RegionStmt) bool { return r.Name == "auto" }
	accepts := func(_ []ast.Stmt, _ map[string]bool) bool { return true }
	if !BuildsAndReturnsLocalStruct(fn, unwrap, auto, accepts) {
		t.Fatal("a returned loop-header accumulator built from a struct literal should qualify")
	}
	block.Value = &ast.Ident{Name: "other"}
	if BuildsAndReturnsLocalStruct(fn, unwrap, auto, accepts) {
		t.Fatal("a block yielding a name that is not the accumulator must not qualify")
	}
}
