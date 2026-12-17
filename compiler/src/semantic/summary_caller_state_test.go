package semantic

import (
	"elisacore/src/ast"
	"testing"
)

// Lazy callee inference runs inside an active caller. Its local region-taint
// inventory must not replace the caller's inventory on return.
func TestLazySummaryPreservesCallerInteriorRegionTaint(t *testing.T) {
	for _, borrowed := range []bool{false, true} {
		a := newSemanticHardeningTestAnalyzer()
		a.globalScope = NewScope(nil)
		a.currentScope = NewScope(a.globalScope)
		a.returnProvenanceInProgress = map[*ast.FuncDecl]bool{}
		a.returnBorrowedOwnerRefInProgress = map[*ast.FuncDecl]bool{}
		root := &Symbol{Name: "caller_root"}
		a.currentStructInteriorRegionTaint = map[*Symbol]string{root: "caller_region"}
		fn := &ast.FuncDecl{Name: "callee"}
		typ := &FuncType{Name: "callee", Return: &RefType{Elem: &BuiltinType{Name: "i64"}}}
		if borrowed {
			a.inferFuncReturnBorrowedOwnerRefs(fn, typ)
		} else {
			a.inferFuncReturnProvenance(fn, typ)
		}
		if a.currentStructInteriorRegionTaint[root] != "caller_region" {
			t.Fatalf("borrowed=%t: lost caller region taint", borrowed)
		}
	}
}

// A callee's local borrows (`items = &m.items`) belong to the callee. Lazy inference must leave
// the caller's live borrows as they were: the callee's `m` is not the caller's `m`.
func TestLazySummaryKeepsCallerAliasState(t *testing.T) {
	file := parseIncrementalSessionFile(t, `struct Box:
    items: mutable darray[i64]

def first(m: mutable Box&) -> mutable i64&?:
    return null if m.items.count == 0
    items: mutable darray[i64]& = &m.items
    return &items[0]
`)
	result := Analyze(file)
	if len(result.Errors()) != 0 {
		t.Fatal(result.Errors())
	}
	fn := testFuncDeclByName(t, file, "first")
	for _, borrowed := range []bool{false, true} {
		a := result.analyzer
		a.currentScope = NewScope(a.globalScope)
		a.returnProvenanceInProgress = map[*ast.FuncDecl]bool{}
		a.returnBorrowedOwnerRefInProgress = map[*ast.FuncDecl]bool{}
		held := &Symbol{Name: "held"}
		a.currentAliasAccesses = map[string]aliasAccessState{"other": {ReadShared: 1}}
		a.currentAliasBindings = map[*Symbol]aliasAccessBinding{held: {Roots: []string{"other"}}}
		typ := &FuncType{Name: "first", Params: []Type{&RefType{Elem: &BuiltinType{Name: "i64"}, Mutable: true}}, Return: &RefType{Elem: &BuiltinType{Name: "i64"}, Mutable: true, State: RefStateNullable}}
		if borrowed {
			a.inferFuncReturnBorrowedOwnerRefs(fn, typ)
		} else {
			a.inferFuncReturnProvenance(fn, typ)
		}
		if len(a.currentAliasBindings) != 1 || len(a.currentAliasAccesses) != 1 || a.currentAliasAccesses["other"].ReadShared != 1 {
			t.Fatalf("borrowed=%t: callee borrows reached the caller: bindings=%v accesses=%v", borrowed, a.currentAliasBindings, a.currentAliasAccesses)
		}
	}
}
