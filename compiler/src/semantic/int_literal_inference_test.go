package semantic

import (
	"strings"
	"testing"
)

func TestAnalyzeUnsuffixedIntegerLiteralsInUnsignedContexts(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "int_literal_unsigned_contexts.elisa", `
struct PendingGotoStore layout(soa):
	name_key: usize
	depth: usize

def build(owner: Arena, items: darray[usize]) -> usize:
	alloc: mutable Arena& = (&owner).cast[mutable Arena&]
	in alloc:
		pending: mutable PendingGotoStore = zeroed
		pending.push(1, 2)
		total: mutable usize = 0
		index: mutable usize = 0
		if items.count > 0:
			total <- total + items[0]
		for row in pending.rows():
			total <- total + row.name_key + row.depth
		index <- index + 1
		chunk: view[usize] = items[0:1]
		total <- total + chunk[0]
		return total
`)
}

// A named constant substituted into a match arm carries a typed literal the user never
// wrote, so the numeric suffix lint stays quiet about it.
func TestAnalyzeNamedConstMatchArmHasNoSuffixWarning(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "named_const_match_arm.elisa", `
const K: i32 = 3

def classify(x: i32) -> i32:
	return match x:
		K:
			1
		_:
			0
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	for _, warning := range result.Warnings() {
		if strings.Contains(warning, "numeric literal suffix") {
			t.Fatalf("unexpected suffix warning on a substituted constant: %s", warning)
		}
	}
}
