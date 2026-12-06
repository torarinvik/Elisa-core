//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A view assigned in one arm of a match statement must keep its region after the arms
// join, as it does after an if (region_ref_join_test.go).

func regionMatchRefJoinSource(arms string) string {
	return `def bad(pick: i64) -> i64:
    can Memory.Allocate, Abort.Panic:
        region outer(4096):
            outer_bytes: mutable darray[u8] @outer = [65.u8()]
            retained: mutable sview @outer = outer_bytes.as_sview()
            region inner(4096):
                inner_bytes: mutable darray[u8] @inner = [66.u8()]
                local: mutable sview = ""
                match pick:
` + arms + `                retained <- local
                return retained.len
            return retained.len
`
}

const regionMatchRefJoinEscape = `value in region "inner" is stored into longer-lived region "outer"`

func TestRegionMatchRefJoinRejectsTaintedArm(t *testing.T) {
	cases := map[string]string{
		"tainted_wildcard_arm": `                    0:
                        local <- retained
                    _:
                        local <- inner_bytes.as_sview()
`,
		"tainted_literal_arm": `                    0:
                        local <- inner_bytes.as_sview()
                    _:
                        local <- retained
`,
	}
	for name, arms := range cases {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "region_match_ref_join_"+name+".elisa", regionMatchRefJoinSource(arms))
		joined := strings.Join(result.Errors(), "\n")
		if !strings.Contains(joined, regionMatchRefJoinEscape) {
			t.Fatalf("%s: want the region escape rejected, got: %s", name, joined)
		}
	}
}

func TestRegionMatchRefJoinAcceptsUntaintedArms(t *testing.T) {
	cases := map[string]string{
		// Every arm reassigns the view to the outer region.
		"all_arms_outer": `                    0:
                        local <- retained
                    _:
                        local <- retained
`,
		// The tainted arm leaves the function, so it never reaches the join.
		"tainted_arm_returns": `                    0:
                        local <- inner_bytes.as_sview()
                        return 0
                    _:
                        local <- retained
`,
	}
	for name, arms := range cases {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "region_match_ref_join_ok_"+name+".elisa", regionMatchRefJoinSource(arms))
		joined := strings.Join(result.Errors(), "\n")
		if strings.Contains(joined, regionMatchRefJoinEscape) {
			t.Fatalf("%s: want the program accepted, got: %s", name, joined)
		}
	}
}

// An arm that a constant scrutinee or a constant-false guard rules out never reaches
// the join.
func TestRegionMatchRefJoinSkipsUnreachableArms(t *testing.T) {
	cases := map[string]string{
		"other_literal": `                match 1:
                    0:
                        local <- inner_bytes.as_sview()
                    1:
                        local <- retained
`,
		"false_guard": `                match 1:
                    1 if false:
                        local <- inner_bytes.as_sview()
                    _:
                        local <- retained
`,
	}
	for name, match := range cases {
		source := strings.Replace(regionMatchRefJoinSource(""), "                match pick:\n", match, 1)
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "region_match_ref_join_unreachable_"+name+".elisa", source)
		joined := strings.Join(result.Errors(), "\n")
		if strings.Contains(joined, regionMatchRefJoinEscape) {
			t.Fatalf("%s: want the program accepted, got: %s", name, joined)
		}
	}
}
