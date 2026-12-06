package semantic

import "testing"

// A write through a scalar reference (`alias <- 0`) changes the place the reference is bound to,
// so a fact asserted about that place must not prove a later obligation. The reference stays
// bound to its place across the write.
func TestWriteThroughAliasDropsFactsOfItsPlace(t *testing.T) {
	cases := map[string]string{
		"local": `
def corrupt(target: i64) -> i64 where result > 0:
    mutable local: i64 = target
    assert local > 0
    alias: mutable i64& = &local
    alias <- 0
    return local
`,
		"field": `
struct Positive:
    value: mutable i64 where value > 0

def corrupt(target: mutable Positive&) -> Positive:
    assert target.value > 0
    alias: mutable i64& = &target.value
    alias <- 0
    return Positive{value: target.value}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
				t, "where_alias_write_stale.elisa", src, AnalyzeOptions{})
			if hasProofOutcome(result, ProofProvenLinear) || hasProofOutcome(result, ProofProvenSMT) {
				t.Fatalf("a stale fact proved the refinement after a write through its alias; proofs: %v",
					result.ProofReport)
			}
			if !hasProofOutcome(result, ProofRuntime) {
				t.Fatalf("expected the refinement to stay unproven; proofs: %v", result.ProofReport)
			}
		})
	}
}
