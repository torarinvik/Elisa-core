package semantic

import "testing"

// A dynamic array declared from a list literal has as many elements as the literal,
// until something changes its length.
func TestListLiteralLengthIsKnown(t *testing.T) {
	const prelude = `
def one(values: view[i64]) -> i64:
    requires values.len == 1
    values[0]

def same(left: view[i64], right: view[i64]) -> i64:
    requires left.len == right.len
    left.len.i64()
`
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"one_element", `
def use() -> i64 can[Abort.Panic, Memory.Allocate]:
    beginning: darray[i64] = [0]
    one(beginning[0:beginning.count])
`, 0},
		{"equal_literals", `
def use() -> i64 can[Abort.Panic, Memory.Allocate]:
    beginning: darray[i64] = [0]
    ending: darray[i64] = [5]
    same(beginning[0:1], ending[0:1])
`, 0},
		{"empty_literal", `
def use() -> i64 can[Abort.Panic, Memory.Allocate]:
    values: darray[i64] = []
    0 if values.count == 0 else one(values[0:0])
`, 0},
		{"grown_after_declaration", `
def use() -> i64 can[Abort.Panic, Memory.Allocate]:
    values: mutable darray[i64] = [0]
    values.push(1)
    one(values[0:values.count])
`, 1},
		{"different_lengths", `
def use() -> i64 can[Abort.Panic, Memory.Allocate]:
    beginning: darray[i64] = [0, 1]
    ending: darray[i64] = [5]
    same(beginning[0:beginning.count], ending[0:ending.count])
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", prelude+tc.body).Errors()
			if len(errs) != tc.failures {
				t.Fatalf("want %d errors, got %d: %v", tc.failures, len(errs), errs)
			}
		})
	}
}
