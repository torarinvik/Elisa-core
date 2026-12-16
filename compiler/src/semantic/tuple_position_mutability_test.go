package semantic

import (
	"strings"
	"testing"
)

// `pair[0]` and `pair.a` are one place, and the fields of a tuple are immutable however the
// tuple itself is bound.
func TestTuplePositionsAreAsImmutableAsTheirFields(t *testing.T) {
	for _, test := range []struct{ named, positional, want string }{
		{"pair.a <- 3", "pair[0] <- 3", `field "a" is immutable`},
		{"pair.b += 3", "pair[1] += 3", `field "b" is immutable`},
		{"held.a <- 3", "held[0] <- 3", `field "a" is immutable`},
		{"raise_by(&pair.a)", "raise_by(&pair[0])", `argument 1 to "raise_by" expects mutable i64&`},
		{"row.values.push(4)", "row[0].push(4)", "darray push requires a mutable darray receiver"},
		{"last = row.values.pop()", "last = row[0].pop()", "darray pop requires a mutable darray receiver"},
	} {
		for _, statement := range []string{test.named, test.positional} {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "tuple_position_mutability.elisa", `
def raise_by(value: mutable i64&) -> void:
    value <- value + 1

def change(held: mutable (a: i64, b: i64)&) -> void:
    can Memory.Allocate, Abort.Panic:
        pair: mutable (a: i64, b: i64) = (4, 5)
        values: darray[i64] = [1]
        row: mutable (values: darray[i64], b: i64) = (values, 2)
        `+statement+`
`)
			if found := strings.Join(result.Errors(), "\n"); !strings.Contains(found, test.want) {
				t.Errorf("%s: got %q, want %q", statement, found, test.want)
			}
		}
	}
}
