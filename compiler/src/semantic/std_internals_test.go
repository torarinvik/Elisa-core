package semantic

import (
	"os"
	"strings"
	"testing"
)

// The analyzer tests exercise the mechanisms the standard library keeps to itself.
func init() {
	_ = os.Setenv("ELISACORE_STD_INTERNALS", "1")
}

const regionInBlockSource = `
def fill[@r](count: i64) -> darray[i64] @r can[Abort.Panic, Memory.Allocate]:
    values: mutable darray[i64] @r = []
    in r:
        for value in 0..<count |values|:
            values.push(value)
    values
`

func TestInBlockOverRegionIsRefusedInUserSource(t *testing.T) {
	t.Setenv("ELISACORE_STD_INTERNALS", "")
	all := analyzeShortCircuitIndexSource(t, "user_in_block.elisa", regionInBlockSource)
	if !strings.Contains(all, "`in OWNER:` over a region is internal to the standard library") {
		t.Fatalf("a written in-block over a region must be refused, got:\n%s", all)
	}
}

// A region block and an `@r` annotation lower to the same node and stay allowed.
func TestRegionBlocksAndAnnotationsAreNotInBlocks(t *testing.T) {
	t.Setenv("ELISACORE_STD_INTERNALS", "")
	source := strings.Replace(regionInBlockSource, "    in r:\n        for value in 0..<count |values|:\n            values.push(value)\n", "    region scratch(64):\n        for value in 0..<count |values|:\n            values.push(value)\n", 1)
	all := analyzeShortCircuitIndexSource(t, "region_block.elisa", source)
	if strings.Contains(all, "internal to the standard library") {
		t.Fatalf("a region block is not an in-block, got:\n%s", all)
	}
}
