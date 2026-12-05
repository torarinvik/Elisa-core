package semantic

import (
	"strings"
	"testing"
)

// `for k in 0..<(i + 1)` with i < values.count keeps k <= i, so values[k] is in bounds.
func TestLoopToSuccessorOfBoundedIndexIsInBounds(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "successor_bound.elisa", `
def prefix_sum(values: darray[i64]&) -> i64:
    total: mutable i64 = 0
    for index in 0..<values.count |total|:
        for earlier in 0..<(index + 1.usize()) |total|:
            total <- total + values[earlier]
    return total
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if all := allDiagnostics(result); strings.Contains(all, "unchecked index") {
		t.Fatalf("a loop up to index + 1 should stay in bounds, got:\n%s", all)
	}
}

// One past the successor can reach the length itself, so it proves nothing.
func TestLoopPastSuccessorOfBoundedIndexStaysChecked(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "past_successor_bound.elisa", `
def prefix_sum(values: darray[i64]&) -> i64:
    total: mutable i64 = 0
    for index in 0..<values.count |total|:
        for earlier in 0..<(index + 2.usize()) |total|:
            total <- total + values[earlier]
    return total
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if all := allDiagnostics(result); !strings.Contains(all, "unchecked index") {
		t.Fatalf("a loop up to index + 2 must stay checked, got:\n%s", all)
	}
}
