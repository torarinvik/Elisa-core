package semantic

import (
	"strings"
	"testing"
)

func analyzeShortCircuitIndexSource(t *testing.T, name string, src string) string {
	t.Helper()
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, name, src, AnalyzeOptions{EnforceUnsafePermissions: true})
	return allDiagnostics(result)
}

// A bounded quantifier parses as `not (0 <= k and k < n) or P`, so P runs only for k in
// range. An ensure that indexes with k under an outer `or` is therefore pure: it must not be
// charged with Unsafe.UncheckedIndex.
func TestEnsureRangeQuantifierUnderOrIndexesInBounds(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "ensure_quantifier_or.elisa", `
struct Fact:
    known: bool

def clear(facts: mutable darray[Fact]&) -> void:
    ensure facts.count == 0 or (forall fact_index in 0..<facts.count:
        not facts[fact_index].known)
    for index in 0..<facts.count |facts|:
        facts[index] <- Fact{known: false}
`)
	if strings.Contains(all, "must be pure") || strings.Contains(all, "unchecked index") {
		t.Fatalf("quantifier range guard should prove the ensure's index, got:\n%s", all)
	}
}

// The right operand of `and` runs only when the left one held.
func TestShortCircuitAndGuardProvesIndex(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "and_guard_index.elisa", `
def is_zero(values: darray[i64]&, index: usize) -> bool:
    return index < values.count and values[index] == 0
`)
	if strings.Contains(all, "unchecked index") {
		t.Fatalf("`index < values.count and values[index]` should be in bounds, got:\n%s", all)
	}
}

// The right operand of `or` runs when the left one failed, so a guard that held proves nothing.
func TestShortCircuitOrGuardDoesNotProveIndex(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "or_guard_index.elisa", `
def is_zero(values: darray[i64]&, index: usize) -> bool:
    return index < values.count or values[index] == 0
`)
	if !strings.Contains(all, "unchecked index") {
		t.Fatalf("`index < values.count or values[index]` must stay unchecked, got:\n%s", all)
	}
}

// A guard's fact ends with its chain: it must not prove an index after the expression.
func TestShortCircuitGuardFactEndsWithChain(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "guard_fact_scope.elisa", `
def read(values: darray[i64]&, index: usize) -> i64:
    in_range: bool = index < values.count and index > 0
    return values[index]
`)
	if !strings.Contains(all, "unchecked index") {
		t.Fatalf("a chain's guard leaked past the chain, got:\n%s", all)
	}
}
