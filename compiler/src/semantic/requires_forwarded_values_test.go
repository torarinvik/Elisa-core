//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

func TestForwardedValueContract(t *testing.T) {
	const source = `
def inner[Lanes: usize, Size: usize](width: usize) -> usize:
    requires Size == 4 * Lanes
    width

def outer[Count: usize, Total: usize](width: usize) -> usize:
    requires Total == 4 * Count
    inner[Count, Total](width)

def main() -> i32:
    0 if outer[16, 64](8) == 8 else 1
`
	const subject = "precondition of inner"
	for _, tc := range []struct {
		name, program string
		want          ProofOutcome
	}{
		{"renamed", source, ProofProvenLinear},
		{"swapped", strings.Replace(source, "inner[Count, Total]", "inner[Total, Count]", 1), ProofRuntime},
		{"different multiplier", strings.Replace(source, "4 * Lanes", "5 * Lanes", 1), ProofRuntime},
		{"no assumption", strings.Replace(source, "    requires Total == 4 * Count", "", 1), ProofRuntime},
		{"named constant", "const RUNS: usize = 4\n" + strings.ReplaceAll(source, "4 *", "RUNS *"), ProofProvenLinear},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeTreeTestSource(t, "forward.elisa", tc.program)
			if countProofs(result, tc.want, subject) != 1 {
				t.Fatalf("expected %v for %s, got %+v", tc.want, subject, result.ProofReport)
			}
		})
	}
}
