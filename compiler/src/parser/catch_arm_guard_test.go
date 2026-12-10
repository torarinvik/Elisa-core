package parser

import (
	"testing"

	"elisacore/src/ast"
)

// A catch arm takes a guard after its head, as a match arm does: `error e if cond:`,
// `E.Bad(x) if cond:` and a bare variant name all keep the guard on the arm.
func TestParseCatchArmGuards(t *testing.T) {
	file, errs := parseSourceFile(t, `
error E:
    Bad(code: i64)
    Worse

extern f() -> i64 error[E]

def run(limit: i64) -> i64:
    return catch f():
        value:
            value
        E.Bad(code) if code > limit:
            1
        Worse if limit > 0:
            2
        error failure if limit < 0:
            3
        error other:
            4
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn := file.Decls[2].(*ast.FuncDecl)
	catch := fn.Body[0].(*ast.ReturnStmt).Value.(*ast.CatchExpr)
	if catch.Success.Guard != nil {
		t.Fatalf("success arm has a guard: %#v", catch.Success.Guard)
	}
	if len(catch.Arms) != 4 {
		t.Fatalf("expected 4 error arms, got %d", len(catch.Arms))
	}
	for index, arm := range catch.Arms[:3] {
		if arm.Guard == nil {
			t.Fatalf("arm %d (%s) lost its guard", index, arm.Name)
		}
	}
	if catch.Arms[3].Guard != nil {
		t.Fatalf("unguarded arm gained a guard")
	}
	if len(catch.Arms[0].Payload) != 1 || !catch.Arms[2].ErrorBinding {
		t.Fatalf("guard parsing disturbed the arm heads: %#v", catch.Arms)
	}
}

// The success arm takes every value, so a guard on it is refused.
func TestParseCatchSuccessArmGuardIsRejected(t *testing.T) {
	_, errs := parseSourceFile(t, `
error E:
    Bad

extern f() -> i64 error[E]

def run(limit: i64) -> i64:
    return catch f():
        value if limit > 0:
            value
        error other:
            0
`)
	if len(errs) == 0 {
		t.Fatalf("expected an error for a guarded success arm")
	}
}
