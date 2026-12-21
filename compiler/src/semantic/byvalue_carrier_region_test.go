package semantic

import "testing"

// A by-value container parameter that is handed on and returned through a local shares its
// region with the result, as it does when the parameter itself is returned.
func TestByValueContainerReturnedThroughLocal(t *testing.T) {
	const prelude = `
def word(record: mutable darray[u8], value: u8) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    record.push(value)
    record
`
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"declared_from_call", `
def encode(input: mutable darray[u8]) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    encoded: mutable darray[u8] = word(input, 3)
    encoded
`, 0},
		{"accumulator_from_call", `
def encode(input: mutable darray[u8], values: view[u8]) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    for value in values |encoded: mutable darray[u8] = word(input, 3)| -> encoded:
        encoded <- word(encoded, value)
`, 0},
		{"accumulator_from_parameter", `
def encode(input: mutable darray[u8], values: view[u8]) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    for value in values |encoded: mutable darray[u8] = input| -> encoded:
        encoded <- word(encoded, value)
`, 0},
		{"built_by_a_nested_call", `
def start(magic: u8) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    record: mutable darray[u8] = []
    record.push(magic)
    record

def encode(done: u8) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    word(word(start(1), done), done)
`, 0},
		{"another_value_returned", `
def encode(input: mutable darray[u8], spare: mutable darray[u8], swap: bool) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    encoded: mutable darray[u8] = word(input, 3)
    if swap:
        encoded <- word(spare, 4)
    encoded
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", prelude+tc.body).Errors()
			if (len(errs) == 0) != (tc.failures == 0) {
				t.Fatalf("want failure=%v, got %d errors: %v", tc.failures != 0, len(errs), errs)
			}
		})
	}
}
