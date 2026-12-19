//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A guard that returns early on `a or b` leaves `not a and not b` for the code after it. A
// named constant in `a` is as read-only as a literal, so the fact must survive the guard.
func TestEarlyReturnOrGuardKeepsNamedConstantFact(t *testing.T) {
	const helper = `const Size: usize = 64
const Plain = 64

def read_word(bytes: view[u8], at: usize) -> u64:
    requires bytes.len >= 8 and at <= bytes.len - 8
    bytes[at].u64()

`
	for _, tc := range []struct {
		name, guard string
		reject      bool
	}{
		{"literal", "bytes.len < 64 or read_word(bytes, 56) != 0", false},
		{"typed_constant", "bytes.len < Size or read_word(bytes, 56) != 0", false},
		{"untyped_constant", "bytes.len < Plain or bytes[0] == 0", false},
		{"constant_alone", "bytes.len < Size", false},
		{"too_short", "bytes.len < 4 or bytes[0] == 0", true},
		{"and_does_not_bound", "bytes.len < Size and bytes[0] == 0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := helper + "def f(bytes: view[u8]) -> u64?:\n    return null if " + tc.guard + "\n    read_word(bytes, 0)\n"
			result := analyzeContractStrict(t, "or_guard_"+tc.name+".elisa", source)
			rejected := strings.Contains(allDiagnostics(result), "precondition of")
			if rejected != tc.reject {
				t.Fatalf("reject=%v, want %v: %s", rejected, tc.reject, allDiagnostics(result))
			}
		})
	}
}
