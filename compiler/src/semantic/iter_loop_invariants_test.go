package semantic

import (
	"strings"
	"testing"
)

// A loop over a view proves its leading invariants by induction, and a loop expression's
// result carries them to the function's postcondition.
func TestIterLoopInvariantReachesEnsure(t *testing.T) {
	for _, tc := range []struct {
		name, header, invariant, update string
		proved                          bool
	}{
		{"enumerate", "for index, cost in distance.enumerate()", "best < distance.len.i64()", "best <- index.i64()", true},
		{"plain", "for cost in distance", "best < 1", "best <- 0", true},
		{"range", "for index in 0..<distance.len", "best < distance.len.i64()", "best <- index.i64()", true},
		{"array", "for index, cost in owned.enumerate()", "best < owned.count.i64()", "best <- index.i64()", true},
		{"not_preserved", "for index, cost in distance.enumerate()", "best < distance.len.i64()", "best <- index.i64() + 1", false},
		{"not_established", "for cost in distance", "best >= 0", "best <- 0", false},
		{"names_element", "for cost in distance", "best <= cost", "best <- cost", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bound := "distance.len.i64()"
			if tc.name == "array" {
				bound = "owned.count.i64()"
			}
			src := `
def nearest(distance: view[i64], owned: darray[i64]&) -> i64 can[Abort.Panic]:
    ensure result < ` + bound + ` or result < 1
    ` + tc.header + ` |best: mutable i64 = -1| -> best:
        invariant ` + tc.invariant + `
        if distance.len > 0:
            ` + tc.update + `
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			refused := false
			for _, e := range errs {
				refused = refused || strings.Contains(e, "ensure postcondition of \"nearest\" could not be proven")
			}
			if refused == tc.proved || (tc.proved && len(errs) != 0) {
				t.Fatalf("proved=%v expected, got %v", tc.proved, errs)
			}
		})
	}
}
