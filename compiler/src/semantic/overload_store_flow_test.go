package semantic

import (
	"strings"
	"testing"
)

const overloadStoreFlowSource = `struct Holder:
    kept: mutable darray[i64] = []

module Tables:
    public:
        def note(items: darray[i64]&, holder: mutable Holder&) -> bool:
            BODY

        SECOND

        def pass_on(items: darray[i64]&, holder: mutable Holder&) -> bool:
            note(items, holder)

        def fill(holder: mutable Holder&) -> bool:
            can Memory.Allocate, Abort.Panic:
                items: mutable darray[i64] = []
                items.push(1)
                pass_on(items, holder)

        def fill_directly(holder: mutable Holder&) -> bool:
            can Memory.Allocate, Abort.Panic:
                items: mutable darray[i64] = []
                items.push(1)
                note(items, holder)

THIRD
`

// A second function of the same name does not make a call store its arguments, when the number
// of arguments tells which one runs. What that one stores is still refused.
func TestStoreFlowTellsOverloadsApartByArgumentCount(t *testing.T) {
	const reads, keeps = "items.count == holder.kept.count", "holder.kept <- items\n            holder.kept.count == 0"
	const threeNumbers = "def note(first: i64, second: i64, third: i64) -> bool:\n            first + second == third"
	for name, test := range map[string]struct {
		body, second, third string
		refused             bool
	}{
		"alone":                                {reads, "", "", false},
		"another number of arguments":          {reads, threeNumbers, "", false},
		"another module":                       {reads, threeNumbers, "def note(first: i64) -> i64:\n    first", false},
		"the called one keeps its argument":    {keeps, threeNumbers, "", true},
		"a default makes both fit":             {reads, "def note(first: i64, second: i64, third: i64 = 0) -> bool:\n            first + second == third", "", true},
		"the same number in another module":    {reads, threeNumbers, "def note(first: i64, second: i64) -> i64:\n    first + second", true},
		"only one keeps, and it is not called": {reads, "def note(items: darray[i64], holder: mutable Holder&, count: i64) -> bool:\n            holder.kept <- items\n            count == 0", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			source := strings.NewReplacer("BODY", test.body, "SECOND", test.second, "THIRD", test.third).Replace(overloadStoreFlowSource)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "overloads.elisa", source).Errors(), "\n")
			if refused := strings.Contains(errors, "call may store a value in region"); refused != test.refused || !test.refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
			}
		})
	}
}
