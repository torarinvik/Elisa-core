package semantic

import (
	"strings"
	"testing"
)

// An empty list literal in one branch of a conditional with no expected type is
// typed by the other branch; with no other branch to go by it is still refused.
func TestEmptyListBranchTakesOtherBranchType(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		refused      bool
	}{
		{"empty_else", `
def pick(flag: bool) -> darray[i64] can[Abort.Panic, Memory.Allocate]:
    graded, program =
        program: darray[i64] = [1, 2]
        (flag, program if flag else [])
    program if graded else program
`, false},
		{"empty_then", `
def pick(flag: bool) -> darray[i64] can[Abort.Panic, Memory.Allocate]:
    graded, program =
        program: darray[i64] = [1, 2]
        (flag, [] if flag else program)
    program if graded else program
`, false},
		{"both_empty", `
def pick(flag: bool) -> bool can[Abort.Panic, Memory.Allocate]:
    graded, program =
        (flag, [] if flag else [])
    graded
`, true},
		{"other_branch_not_a_list", `
def pick(flag: bool) -> bool can[Abort.Panic, Memory.Allocate]:
    graded, program =
        (flag, 3 if flag else [])
    graded
`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", tc.source).Errors()
			refused := false
			for _, err := range errs {
				if strings.Contains(err, "empty list literal") || strings.Contains(err, "ternary branches are incompatible") {
					refused = true
				}
			}
			if refused != tc.refused || (!tc.refused && len(errs) != 0) {
				t.Fatalf("refused=%v, want %v: %v", refused, tc.refused, errs)
			}
		})
	}
}
