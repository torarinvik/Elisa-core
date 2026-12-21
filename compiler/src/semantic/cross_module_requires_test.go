package semantic

import "testing"

// A callee's `requires` is written in ITS namespace: `requires last >= ID_MIN` inside
// `module Ids`. The caller has to spell the same constant `Ids::ID_MIN`, so the goal and
// the caller's guard facts named the constant differently and never unified — a guard that
// literally IS the precondition proved nothing. Within one module the two spellings agree,
// which is why this only appeared across a module boundary.
func TestCrossModuleRequiresDischargesAgainstCallerGuards(t *testing.T) {
	src := `module Ids:
    const ID_MIN: i64 = 0
    const ID_MAX: i64 = 100

    def next_id(last: i64) -> i64:
        requires last >= ID_MIN
        requires last < ID_MAX
        ensure result == last + 1
        last + 1

module Caller:
    def bump(cursor: i64) -> i64:
        if cursor < Ids::ID_MIN:
            0
        elif cursor >= Ids::ID_MAX:
            0
        else:
            Ids::next_id(cursor)
`
	r := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cross_module_requires.elisa", src, AnalyzeOptions{EnforceStrictProofs: true})
	if errs := r.Errors(); len(errs) != 0 {
		t.Fatalf("guards naming the callee's own constants must discharge its requires, got:\n%s", allDiagnostics(r))
	}
}

// The same call inside the declaring module always worked; keep it working.
func TestSameModuleRequiresStillDischarges(t *testing.T) {
	src := `module Ids:
    const ID_MIN: i64 = 0
    const ID_MAX: i64 = 100

    def next_id(last: i64) -> i64:
        requires last >= ID_MIN
        requires last < ID_MAX
        ensure result == last + 1
        last + 1

    def bump(cursor: i64) -> i64:
        if cursor < ID_MIN:
            0
        elif cursor >= ID_MAX:
            0
        else:
            next_id(cursor)
`
	r := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "same_module_requires.elisa", src, AnalyzeOptions{EnforceStrictProofs: true})
	if errs := r.Errors(); len(errs) != 0 {
		t.Fatalf("an in-module requires must still discharge, got:\n%s", allDiagnostics(r))
	}
}

// A caller whose guards do NOT establish the precondition must still be told.
func TestCrossModuleRequiresStillReportsMissingGuard(t *testing.T) {
	src := `module Ids:
    const ID_MIN: i64 = 0
    const ID_MAX: i64 = 100

    def next_id(last: i64) -> i64:
        requires last >= ID_MIN
        requires last < ID_MAX
        ensure result == last + 1
        last + 1

module Caller:
    def bump(cursor: i64) -> i64:
        Ids::next_id(cursor)
`
	r := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cross_module_requires_unguarded.elisa", src, AnalyzeOptions{EnforceStrictProofs: true})
	if !contains(allDiagnostics(r), `precondition of "next_id"`) {
		t.Fatalf("an unguarded cross-module call must still be reported, got:\n%s", allDiagnostics(r))
	}
}

func TestCrossModuleRequiresHelperIdentity(t *testing.T) {
	const source = `module Layout:
    def panels(n: usize) -> usize:
        0 if n == 0 else 1 + (n - 1) / 16

    def consume(n: usize, x: usize) -> usize:
        requires x < panels(n)
        x

module Caller:
    def panels(n: usize) -> usize:
        n

    def run(n: usize, x: usize) -> usize:
        assert(x < `
	for _, helper := range []string{"Layout::panels", "panels"} {
		t.Run(helper, func(t *testing.T) {
			src := source + helper + `(n))
        Layout::consume(n, x)
`
			r := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "requires_helper.elisa", src, AnalyzeOptions{EnforceStrictProofs: true})
			if helper == "Layout::panels" && len(r.Errors()) != 0 {
				t.Fatal(allDiagnostics(r))
			}
			if helper == "panels" && !contains(allDiagnostics(r), `precondition of "consume"`) {
				t.Fatalf("unrelated helper must not prove the contract: %s", allDiagnostics(r))
			}
		})
	}
}

func TestRequiresRepeatedIntegerBound(t *testing.T) {
	// Exercise a forward declaration, before the contract's helper name
	// has been qualified by analysis of the callee body.
	const prefix = `module Layout:
    struct Shape:
        rows: usize
        width: usize

    def drive(shape: Shape&, other: Shape&) -> usize:
        project(shape, `
	const suffix = `)

    def runs(shape: Shape&) -> usize:
        for row in 0..<shape.rows |total: usize = 0| -> total:
            total <- total + shape.width

    def project(shape: Shape&, stop: usize) -> usize:
        requires stop <= runs(shape)
        stop
`
	for _, test := range []struct {
		bound string
		valid bool
	}{
		{"runs(shape)", true},
		{"runs(other)", false},
		{"runs(shape) + 1", false},
	} {
		t.Run(test.bound, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "repeated_bound.elisa", prefix+test.bound+suffix, AnalyzeOptions{EnforceStrictProofs: true})
			if test.valid && len(result.Errors()) != 0 {
				t.Fatal(allDiagnostics(result))
			}
			if !test.valid && !contains(allDiagnostics(result), `precondition of "project"`) {
				t.Fatalf("different bound must still be checked: %s", allDiagnostics(result))
			}
		})
	}
}
