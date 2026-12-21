package semantic

import "testing"

// An element store changes no length: facts over lengths and by-value integers outlive it,
// in straight-line code, at a range end, and in an invariant's proof. A fact about an
// element, a view the body rebinds, and a step the invariant does not cover still fail.
func TestElementStoreKeepsLengthFacts(t *testing.T) {
	const prelude = `
def sift(queue: mutable view[i64], start: usize, size: usize) -> void can[Abort.Panic]:
    requires start < size and size <= queue.len
    queue[start] <- 0

def eight(bytes: view[u8]) -> i64:
    requires bytes.len == 8
    0

def positive(value: i64) -> i64:
    requires value > 0
    value
`
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"length_fact_after_store", `
def run(queue: mutable view[i64], size: usize) -> void can[Abort.Panic]:
    requires size > 1 and size <= queue.len
    queue[0] <- queue[size - 1]
    sift(queue, 0, size - 1)
`, 0},
		{"element_fact_after_store", `
def run(queue: mutable view[i64]) -> i64 can[Abort.Panic]:
    requires queue.len > 0 and queue[0] > 0
    queue[0] <- 0
    positive(queue[0])
`, 1},
		{"range_end_of_stored_view", `
def run(bytes: view[u8], values: mutable view[i64]) -> bool can[Abort.Panic]:
    return false if bytes.len % 8 != 0 or bytes.len / 8 != values.len
    for place in 0..<values.len |values, filled: mutable bool = true| -> filled:
        values[place] <- eight(bytes[8 * place:8 * place + 8])
        filled <- filled and values[place] == 0
`, 0},
		{"range_end_of_rebound_view", `
def run(bytes: view[u8], source: mutable view[i64]) -> i64 can[Abort.Panic]:
    return 0 if bytes.len % 8 != 0 or bytes.len / 8 != source.len
    values: mutable view[i64] = source
    for place in 0..<values.len |values, total: mutable i64 = 0| -> total:
        total += eight(bytes[8 * place:8 * place + 8])
        values <- values[0:0]
`, 1},
		{"invariant_with_compound_step_and_store", `
def run(ranking: mutable view[i64], weights: view[f64]) -> usize can[Abort.Panic]:
    ensure result <= ranking.len
    return 0 if ranking.len != weights.len
    for index, weight in weights.enumerate() |ranking, waiting: mutable usize = 0| -> waiting:
        invariant waiting <= index and waiting <= ranking.len
        if weight > 0.0:
            ranking[waiting] <- index.i64()
            waiting += 1
`, 0},
		{"invariant_with_too_large_step", `
def run(weights: view[f64]) -> usize can[Abort.Panic]:
    for index, weight in weights.enumerate() |waiting: mutable usize = 0| -> waiting:
        invariant waiting <= index
        if weight > 0.0:
            waiting += 2
`, 1},
		{"invariant_without_length_relation", `
def run(ranking: mutable view[i64], weights: view[f64]) -> usize can[Abort.Panic]:
    for index, weight in weights.enumerate() |ranking, waiting: mutable usize = 0| -> waiting:
        invariant waiting <= index and waiting <= ranking.len
        if weight > 0.0:
            waiting += 1
`, 1},
		{"invariant_over_stored_element", `
def run(ranking: mutable view[i64], weights: view[f64]) -> usize can[Abort.Panic]:
    requires ranking.len > 0 and ranking[0] == 0
    for index, weight in weights.enumerate() |ranking, waiting: mutable usize = 0| -> waiting:
        invariant ranking[0] == 0
        ranking[0] <- 1
        waiting += 1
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
