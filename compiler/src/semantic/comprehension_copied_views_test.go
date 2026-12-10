package semantic

import (
	"strings"
	"testing"
)

// A comprehension that yields each source element unchanged copies the views the source holds;
// replacing the source afterwards leaves the copies valid. A comprehension that slices the
// source's own storage still depends on it.
func TestComprehensionCopyOfViewsSurvivesSourceReplacement(t *testing.T) {
	copied := `def f(text: sview, adopting: bool) -> usize:
    can Memory.Allocate, Abort.Panic:
        containers: mutable darray[sview] = [text, text]
        kept: darray[sview] = [name for name in containers if name.len > 0]
        containers <- [] if adopting
        kept.count + containers.count
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "comprehension_copied_views.elisa", copied, AnalyzeOptions{})
	if strings.Contains(allDiagnostics(result), wholeAssignmentStale) {
		t.Fatalf("expected a comprehension copy of views to outlive its source's replacement, got:\n%s", allDiagnostics(result))
	}
}
