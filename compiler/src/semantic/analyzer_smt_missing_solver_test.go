package semantic

import (
	"path/filepath"
	"strings"
	"testing"
)

// A postcondition only the solver can prove fails when the solver cannot start; the diagnostic
// must say that the solver never ran, not only that the goal could not be proven.
func TestUnprovenEnsureNamesSolverThatCouldNotStart(t *testing.T) {
	src := `
def larger(a: usize, b: usize) -> usize:
    ensure result >= a
    return a if a > b else b
`
	missing := filepath.Join(t.TempDir(), "missing-z3")
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
		t, "missing_solver_ensure.elisa", src,
		AnalyzeOptions{EnableSMT: true, EnforceStrictProofs: true, SMTSolverBinary: missing},
	)
	errors := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errors, `ensure postcondition of "larger" could not be proven statically`) {
		t.Fatalf("expected an unproven postcondition, got: %s", errors)
	}
	if !strings.Contains(errors, "the SMT solver could not be started") || !strings.Contains(errors, missing) {
		t.Fatalf("expected the diagnostic to name the solver that could not start, got: %s", errors)
	}
}
