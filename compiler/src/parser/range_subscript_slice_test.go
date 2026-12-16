package parser

import (
	"testing"

	"elisacore/src/ast"
)

// A half-open range as a subscript, `a[lo..<hi]`, parses as the slice `a[lo:hi]`.
func TestRangeSubscriptParsesAsSlice(t *testing.T) {
	file, errs, _ := parseSourceWithNotices(t, "def f(a: view[i64]) -> i64:\n    b: view[i64] = a[1..<3]\n    b.len\n")
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	function, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok {
		t.Fatalf("first declaration is %T, want a function", file.Decls[0])
	}
	binding, ok := function.Body[0].(*ast.VarDeclStmt)
	if !ok {
		t.Fatalf("first statement is %T, want a binding", function.Body[0])
	}
	if _, ok := binding.Value.(*ast.SliceExpr); !ok {
		t.Fatalf("a[1..<3] parsed as %T, want a slice", binding.Value)
	}
}

func TestOmittedSliceBounds(t *testing.T) {
	for _, tc := range []struct {
		bounds                   string
		missingStart, missingEnd bool
	}{
		{":", true, true}, {":2", true, false}, {"1:", false, true},
	} {
		file, errs, _ := parseSourceWithNotices(t, "def f(a: view[i64]) -> i64:\n    b: view[i64] = a["+tc.bounds+"]\n    b.len\n")
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		slice := file.Decls[0].(*ast.FuncDecl).Body[0].(*ast.VarDeclStmt).Value.(*ast.SliceExpr)
		if (slice.Start == nil) != tc.missingStart || (slice.End == nil) != tc.missingEnd {
			t.Fatalf("incorrect bounds for %s: %+v", tc.bounds, slice)
		}
	}
}
