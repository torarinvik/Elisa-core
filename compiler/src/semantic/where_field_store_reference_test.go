package semantic

import (
	"strings"
	"testing"
)

// A store through a `mutable Positive&` parameter writes the referenced struct's field, so it must
// re-prove the field's where-predicate exactly as a store into a by-value struct does. Plain and
// compound stores are both field stores.
func TestWhereFieldStoreThroughReferenceIsChecked(t *testing.T) {
	cases := map[string]string{
		"plain store": `
struct Positive:
    value: mutable i64 where value > 0

def update(target: mutable Positive&, value: i64) -> void:
    target.value <- value
`,
		"compound store": `
struct Positive:
    value: mutable i64 where value > 0

def corrupt(target: mutable Positive&) -> void:
    target.value += -2
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
				t, "where_field_store_reference.elisa", src, AnalyzeOptions{})
			if !hasProofOutcome(result, ProofRuntime) {
				t.Fatalf("expected the field store to stay unproven; proof report: %v diags=%q",
					result.ProofReport, allDiagnostics(result))
			}
			diags := allDiagnostics(result)
			if !strings.Contains(diags, "where refinement on field") || !strings.Contains(diags, "could not be proven statically") {
				t.Fatalf("expected the field-refinement diagnostic; got %q", allDiagnostics(result))
			}
		})
	}
}

// A refined value stored through a reference stays accepted without a runtime check.
func TestWhereFieldStoreThroughReferenceProven(t *testing.T) {
	src := `
struct Positive:
    value: mutable i64 where value > 0

def update(target: mutable Positive&, value: i64 where value > 0) -> void:
    target.value <- value
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
		t, "where_field_store_reference_proven.elisa", src, AnalyzeOptions{})
	if len(result.Errors()) != 0 || hasProofOutcome(result, ProofRuntime) {
		t.Fatalf("expected a proven store; errors=%v proofs=%v", result.Errors(), result.ProofReport)
	}
}

func hasProofOutcome(result *Result, outcome ProofOutcome) bool {
	for _, proof := range result.ProofReport {
		if proof.Outcome == outcome {
			return true
		}
	}
	return false
}
