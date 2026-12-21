package semantic

import (
	"strings"
	"testing"
)

// A loop over a view proves its leading invariants by induction, and a loop expression's
// result carries them to the function's postcondition.
func TestIterLoopInvariantReachesEnsure(t *testing.T) {
	for _, tc := range []struct {
		name, header, invariant, update string
		proved                          bool
	}{
		{"enumerate", "for index, cost in distance.enumerate()", "best < distance.len.i64()", "best <- index.i64()", true},
		{"plain", "for cost in distance", "best < 1", "best <- 0", true},
		{"range", "for index in 0..<distance.len", "best < distance.len.i64()", "best <- index.i64()", true},
		{"array", "for index, cost in owned.enumerate()", "best < owned.count.i64()", "best <- index.i64()", true},
		{"not_preserved", "for index, cost in distance.enumerate()", "best < distance.len.i64()", "best <- index.i64() + 1", false},
		{"not_established", "for cost in distance", "best >= 0", "best <- 0", false},
		{"names_element", "for cost in distance", "best <= cost", "best <- cost", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bound := "distance.len.i64()"
			if tc.name == "array" {
				bound = "owned.count.i64()"
			}
			src := `
def nearest(distance: view[i64], owned: darray[i64]&) -> i64 can[Abort.Panic]:
    ensure result < ` + bound + ` or result < 1
    ` + tc.header + ` |best: mutable i64 = -1| -> best:
        invariant ` + tc.invariant + `
        if distance.len > 0:
            ` + tc.update + `
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			refused := false
			for _, e := range errs {
				refused = refused || strings.Contains(e, "ensure postcondition of \"nearest\" could not be proven")
			}
			if refused == tc.proved || (tc.proved && len(errs) != 0) {
				t.Fatalf("proved=%v expected, got %v", tc.proved, errs)
			}
		})
	}
}

// A false guard yields one fact per operand, also when another operand reads an element.
func TestFalseGuardWithElementReadKeepsLengthFact(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
		failures    int
	}{
		{"length_and_elements", "program.len < 4 or counters.len != 3 or program[0] < 0 or program[1] < 0", 0},
		{"elements_only", "program.len < 4 or program[0] < 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
def written(counters: view[i64]) -> i64:
    requires counters.len == 3
    return 0

def run(program: view[i64], counters: view[i64]) -> i64 can[Abort.Panic]:
    return 1 if ` + tc.guard + `
    return written(counters)
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

// The position of an enumerated view lies below its length in the loop body.
func TestEnumeratePositionIsBelowLength(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
		failures    int
	}{
		{"whole_rows", "counters.len % 3 != 0 or counters.len / 3 != rows.len", 0},
		{"unrelated_length", "counters.len % 3 != 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
def written(counters: view[i64]) -> i64:
    requires counters.len == 3
    return 0

def run(rows: view[i64], counters: view[i64]) -> i64 can[Abort.Panic]:
    return 1 if ` + tc.guard + `
    for row, _ in rows.enumerate() |total: mutable i64 = 0| -> total:
        total += written(counters[3 * row:3 * row + 3])
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

// A callee's parameter bound to the caller's immutable literal local reads the literal's
// components, here a view header and a count bound to locals.
func TestLiteralLocalArgumentCarriesViewLength(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
		failures    int
	}{
		{"guarded", "probes == 0 or places.len < probes", 0},
		{"length_unguarded", "probes == 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
struct Settings:
    turns: view[i64]
    probes: usize

struct Judged:
    turns: view[i64]
    probes: usize

def liken(judged: Judged&) -> usize:
    requires judged.probes > 0 and judged.turns.len >= judged.probes
    return judged.turns.len / judged.probes

def run(settings: Settings&) -> usize:
    places: view[i64] = settings.turns
    probes: usize = settings.probes
    return 0 if ` + tc.guard + `
    total: usize =
        judged: Judged = Judged{turns: places, probes: probes}
        liken(judged)
    return total
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

// A range whose end is a quotient by a constant bounds its position like any other stable end.
func TestRangeEndDividedByConstantBoundsPosition(t *testing.T) {
	for _, tc := range []struct {
		name, end string
		failures  int
	}{
		{"constant_divisor", "size / 2", 0},
		{"variable_divisor", "size / parts", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
def sift(queue: view[i64], start: usize, size: usize) -> i64:
    requires start < size and size <= queue.len
    return 0

def heapify(queue: view[i64], size: usize, parts: usize) -> i64 can[Abort.Panic]:
    requires size <= queue.len and parts > 0
    for step in 0..<(` + tc.end + `) |total: mutable i64 = 0| -> total:
        total += sift(queue, size / 2 - 1 - step, size)
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}
