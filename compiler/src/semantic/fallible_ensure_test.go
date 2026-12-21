package semantic

import "testing"

// A function that can fail states its postconditions about the value it produces. They are
// proved at each return of a value, say nothing of an exit that raises, and are known to a
// caller for the value a propagating `try` yields.
func TestEnsureOnFunctionThatCanFail(t *testing.T) {
	const prelude = `
error Fault:
    Bad

def needs(low: i64, high: i64) -> i64:
    requires high >= low
    1
`
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"value_after_raise", `
def kept(count: i64, extra: i64) -> i64 error[Fault]:
    ensure result >= count
    raise Fault.Bad if extra < 0
    count
`, 0},
		{"merged_value", `
def larger(count: i64, extra: i64) -> i64 error[Fault]:
    ensure result >= count
    raise Fault.Bad if extra < 0
    extra if extra > count else count
`, 0},
		{"known_after_try", `
def larger(count: i64, extra: i64) -> i64 error[Fault]:
    ensure result >= count
    raise Fault.Bad if extra < 0
    extra if extra > count else count

def use(count: i64, extra: i64) -> i64 error[Fault]:
    total: i64 = try larger(count, extra)
    needs(count, total)
`, 0},
		{"false_for_the_value", `
def broken(count: i64) -> i64 error[Fault]:
    ensure result > count
    raise Fault.Bad if count < 0
    count
`, 1},
		{"forwarded_union", `
def kept(count: i64) -> i64 error[Fault]:
    raise Fault.Bad if count < 0
    count

def forwards(count: i64) -> i64 error[Fault]:
    ensure result >= 0
    return kept(count)
`, 1},
		{"nothing_promised", `
def kept(count: i64, extra: i64) -> i64 error[Fault]:
    raise Fault.Bad if extra < 0
    extra

def use(count: i64, extra: i64) -> i64 error[Fault]:
    total: i64 = try kept(count, extra)
    needs(count, total)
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
