//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A view assigned on one path of an if, or inside a loop body, must keep its region
// after the paths join: storing it into a longer-lived region afterwards dangles once
// the shorter region is freed.

func regionRefJoinSource(branch string) string {
	return `def bad(choose: bool) -> i64:
    can Memory.Allocate, Abort.Panic:
        region outer(4096):
            outer_bytes: mutable darray[u8] @outer = [65.u8()]
            retained: mutable sview @outer = outer_bytes.as_sview()
            region inner(4096):
                inner_bytes: mutable darray[u8] @inner = [66.u8()]
                local: mutable sview = ""
` + branch + `                retained <- local
                return retained.len
            return retained.len
`
}

func TestRegionRefJoinRejectsTaintedBranches(t *testing.T) {
	cases := map[string]string{
		"if_without_else": `                if choose:
                    local <- inner_bytes.as_sview()
`,
		"if_with_else": `                if choose:
                    local <- inner_bytes.as_sview()
                else:
                    local <- retained
`,
		"for_body": `                for item in [0]:
                    local <- inner_bytes.as_sview()
`,
		"while_body": `                while choose:
                    local <- inner_bytes.as_sview()
`,
	}
	for name, branch := range cases {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "region_ref_join_"+name+".elisa", regionRefJoinSource(branch))
		joined := strings.Join(result.Errors(), "\n")
		if !strings.Contains(joined, `value in region "inner" is stored into longer-lived region "outer"`) {
			t.Fatalf("%s: want the region escape rejected, got: %s", name, joined)
		}
	}
}

func TestRegionRefJoinAcceptsUntaintedPaths(t *testing.T) {
	cases := map[string]string{
		// Every path reaching the join reassigns the view to the outer region.
		"both_arms_outer": `                if choose:
                    local <- retained
                else:
                    local <- retained
`,
		// A literal-false loop body never runs.
		"while_false": `                while false:
                    local <- inner_bytes.as_sview()
`,
		// The tainted arm returns before the join.
		"terminating_arm": `                if choose:
                    local <- inner_bytes.as_sview()
                    return local.len
`,
	}
	for name, branch := range cases {
		result := analyzeFunctionAnalysisTestSource(t, "region_ref_join_ok_"+name+".elisa", regionRefJoinSource(branch))
		if errs := result.Errors(); len(errs) != 0 {
			t.Fatalf("%s: must be allowed, got: %s", name, strings.Join(errs, "\n"))
		}
	}
}
