//go:build cgo

package semantic

import (
	"elisacore/src/ast"
	"testing"
)

// A specialization starts with no aligned-argument rows of its own. It reads the
// rows of calls outside its declaration from the canonical table, receives private
// rows for the calls it owns, and never writes to the canonical table.
func TestCallAlignedAliasArgsOverlayAndCopyDeclRekey(t *testing.T) {
	ownedArgument, foreignArgument := &ast.Ident{Name: "owned"}, &ast.Ident{Name: "foreign"}
	ownedCall := &ast.CallExpr{Func: &ast.Ident{Name: "callee"}, Args: []ast.Expr{ownedArgument}}
	ownedUnrecorded := &ast.CallExpr{Func: &ast.Ident{Name: "other"}}
	foreignCall := &ast.CallExpr{Func: &ast.Ident{Name: "callee"}, Args: []ast.Expr{foreignArgument}}
	rootAnalyzer := &Analyzer{analyzerFunctionRegionState: analyzerFunctionRegionState{
		callAlignedAliasArgs: map[*ast.CallExpr][]ast.Expr{ownedCall: {ownedArgument}, foreignCall: {foreignArgument}},
	}}
	worker := cloneAnalyzerValueForSpecialization(rootAnalyzer).Addr().Interface().(*Analyzer)
	if worker.callAlignedAliasArgs == nil || len(worker.callAlignedAliasArgs) != 0 || worker.noStorageOverlay == nil || len(worker.noStorageOverlay.alignedAliasArgs) != 2 {
		t.Fatal("specialization copied the whole aligned-argument table or lost its canonical base")
	}
	if aligned, present := worker.lookupCallAlignedAliasArgs(foreignCall); !present || len(aligned) != 1 || aligned[0] != foreignArgument {
		t.Fatal("a foreign call lost its canonical aligned arguments")
	}
	if _, present := worker.lookupCallAlignedAliasArgs(ownedUnrecorded); present {
		t.Fatal("a call without a canonical row gained aligned arguments")
	}

	fn := &ast.FuncDecl{Name: "target", Body: []ast.Stmt{
		&ast.ExprStmt{Expr: ownedCall},
		&ast.ExprStmt{Expr: ownedUnrecorded},
	}}
	ctx := &specializationContext{base: &Result{analyzer: rootAnalyzer}, worker: worker, syntax: newSpecializationSyntax(), declarations: map[*ast.FuncDecl]*ast.FuncDecl{}}
	worker.parallel = &parallelWorkerState{specialization: ctx, original: map[*ast.FuncDecl]*ast.FuncDecl{}}
	privateDecl := ctx.copyDecl(fn)
	if ctx.err != nil || privateDecl == nil {
		t.Fatal("copyDecl failed", ctx.err)
	}
	privateCall := privateDecl.Body[0].(*ast.ExprStmt).Expr.(*ast.CallExpr)
	privateUnrecorded := privateDecl.Body[1].(*ast.ExprStmt).Expr.(*ast.CallExpr)
	aligned, present := worker.lookupCallAlignedAliasArgs(privateCall)
	if privateCall == ownedCall || !present || len(aligned) != 1 {
		t.Fatal("copyDecl did not rekey the aligned arguments onto the private call")
	}
	if aligned[0] == ownedArgument || aligned[0] != privateCall.Args[0] {
		t.Fatal("the private row still names canonical argument syntax")
	}
	if _, present := worker.lookupCallAlignedAliasArgs(privateUnrecorded); present {
		t.Fatal("an owned call without a row fell back to a canonical identity")
	}

	replacement := &ast.Ident{Name: "replacement"}
	worker.recordCallAlignedAliasArgs(privateCall, []ast.Expr{replacement})
	worker.recordCallAlignedAliasArgs(foreignCall, []ast.Expr{replacement})
	if aligned, _ := worker.lookupCallAlignedAliasArgs(privateCall); len(aligned) != 1 || aligned[0] != replacement {
		t.Fatal("a private record did not replace the private row")
	}
	if aligned, _ := worker.lookupCallAlignedAliasArgs(foreignCall); len(aligned) != 1 || aligned[0] != replacement {
		t.Fatal("a private record did not shadow the canonical row")
	}
	if len(rootAnalyzer.callAlignedAliasArgs) != 2 || rootAnalyzer.callAlignedAliasArgs[foreignCall][0] != foreignArgument || rootAnalyzer.callAlignedAliasArgs[ownedCall][0] != ownedArgument {
		t.Fatal("a private record reached the canonical table")
	}

	nested := cloneAnalyzerValueForBodyWorker(worker).Addr().Interface().(*Analyzer)
	if nested.noStorageOverlay == worker.noStorageOverlay {
		t.Fatal("a nested worker shares its parent's overlay")
	}
	if aligned, present := nested.lookupCallAlignedAliasArgs(privateCall); !present || aligned[0] != replacement {
		t.Fatal("a nested worker lost its parent's private row")
	}
	nested.recordCallAlignedAliasArgs(privateCall, []ast.Expr{ownedArgument})
	if aligned, _ := worker.lookupCallAlignedAliasArgs(privateCall); aligned[0] != replacement {
		t.Fatal("a nested worker's record reached its parent")
	}
}

// A canonical analyzer has no overlay: its lookups read its own table only.
func TestCallAlignedAliasArgsWithoutOverlay(t *testing.T) {
	call, argument := &ast.CallExpr{}, &ast.Ident{Name: "argument"}
	analyzer := &Analyzer{}
	if _, present := analyzer.lookupCallAlignedAliasArgs(call); present {
		t.Fatal("an empty analyzer reported aligned arguments")
	}
	analyzer.recordCallAlignedAliasArgs(call, []ast.Expr{argument})
	if aligned, present := analyzer.lookupCallAlignedAliasArgs(call); !present || len(aligned) != 1 || aligned[0] != argument {
		t.Fatal("a recorded row was not read back")
	}
	if _, present := analyzer.lookupCallAlignedAliasArgs(nil); present {
		t.Fatal("a nil call reported aligned arguments")
	}
}
