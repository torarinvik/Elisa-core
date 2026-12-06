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

// A record update replaces a field's value, so it must prove that field's where-predicate as a
// construction does; an update with a proven value stays accepted.
func TestWhereRecordUpdateIsChecked(t *testing.T) {
	src := `
struct Positive:
    value: i64 where value > 0

def corrupt(source: Positive) -> Positive:
    return source{value = 0}

def keep(source: Positive) -> Positive:
    return source{value = 43}
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
		t, "where_record_update.elisa", src, AnalyzeOptions{})
	diags := allDiagnostics(result)
	if !strings.Contains(diags, `where refinement on field "value" of Positive is violated`) {
		t.Fatalf("expected the zero update to violate the field refinement; got %q", diags)
	}
	if len(result.Errors()) != 1 {
		t.Fatalf("expected only the zero update to be rejected; got %v", result.Errors())
	}
}
