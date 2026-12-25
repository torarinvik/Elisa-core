package semantic

import (
	"fmt"
	"strings"
	"testing"
)

// An unchanged caller is refused or accepted for what the function it calls does with its
// arguments. The callee's header is the same in every version, so only its body tells.
const retainedCalleeFactsSource = `struct Holder:
    xs: mutable darray[i64] = []
    own: mutable darray[i64] = []

def stash(h: mutable Holder&, xs: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        fresh: mutable darray[i64] = []
        fresh.push(7)
        h.own <- fresh
        STASHES

def forward(h: mutable Holder&, xs: darray[i64]) -> void:
    stash(h, xs)

def left(h: mutable Holder&, xs: darray[i64], n: i64) -> void:
    if n > 0:
        right(h, xs, n - 1)

def right(h: mutable Holder&, xs: darray[i64], n: i64) -> void:
    if n > 9:
        forward(h, xs)
    left(h, xs, n)

`

const (
	retainedCalleeKeeps  = "h.xs <- xs"
	retainedCalleeCopies = "h.xs.extend(xs)"
	retainedCalleeReads  = "h.own.push(xs[0])"
)

// retainedCalleeFactsProgram ends in callers that hand over a local list. The second caller of
// a function gets answers that the first one asked for.
func retainedCalleeFactsProgram(stashes string) string {
	var source strings.Builder
	source.WriteString(strings.Replace(retainedCalleeFactsSource, "STASHES", stashes, 1))
	for i, call := range []string{"stash(h, local)", "stash(h, local)", "h.stash(local)", "forward(h, local)", "forward(h, local)", "left(h, local, 3)", "right(h, local, 4)"} {
		fmt.Fprintf(&source, `def fill_%d(h: mutable Holder&) -> void:
    can Memory.Allocate, Abort.Panic:
        local: mutable darray[i64] = []
        local.push(1)
        %s

`, i, call)
	}
	return source.String()
}

// updateMatchesFreshAnalysis follows the edits from the first source on, each time through a
// stored state, and compares every result with a fresh analysis. It returns the refusals.
func updateMatchesFreshAnalysis(t *testing.T, sources ...string) []int {
	t.Helper()
	first, state := AnalyzeRetained(retainedParse(t, sources[0]), retainedParse(t, sources[0]), []byte(sources[0]), AnalyzeOptions{})
	refusals := []int{len(first.Errors())}
	for step, source := range sources[1:] {
		data, err := state.MarshalState()
		if err != nil {
			t.Fatal(err)
		}
		if state, err = RestoreAnalysisState(data); err != nil {
			t.Fatal(err)
		}
		updated, err := state.Update(retainedParse(t, source), retainedParse(t, source), []byte(source))
		if err != nil {
			t.Fatalf("edit %d was not followed: %v", step, err)
		}
		fresh := AnalyzeWithOptions(retainedParse(t, source), AnalyzeOptions{})
		if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
			t.Fatalf("edit %d: the update says\n%s\na fresh analysis says\n%s", step, got, want)
		}
		refusals = append(refusals, len(updated.Errors()))
	}
	return refusals
}

func TestRetainedCallersFollowWhatACalleeStores(t *testing.T) {
	keeps, copies, reads := retainedCalleeFactsProgram(retainedCalleeKeeps), retainedCalleeFactsProgram(retainedCalleeCopies), retainedCalleeFactsProgram(retainedCalleeReads)
	for name, sources := range map[string][]string{
		"starts to keep": {copies, keeps, copies, keeps},
		"stops keeping":  {keeps, reads, keeps},
		"still copies":   {copies, reads, copies},
	} {
		t.Run(name, func(t *testing.T) {
			withOneAndTwoWorkers(t, func(t *testing.T) {
				refusals := updateMatchesFreshAnalysis(t, sources...)
				for i, source := range sources {
					if want := source == keeps; (refusals[i] != 0) != want {
						t.Fatalf("version %d has %d refusals", i, refusals[i])
					}
				}
			})
		})
	}
}

// A view into an argument ends when the callee starts to write the storage under it.
func TestRetainedCallersFollowWhatACalleeWrites(t *testing.T) {
	const counts = `struct Reader:
    owned: mutable darray[u8]
    count: mutable i64

def bytes_of(owned: darray[u8]&) -> view[u8]:
    return owned[0..<owned.count]

def note(reader: mutable Reader&) -> void:
    can Memory.Allocate, Abort.Panic:
        reader.count <- 1

def first(reader: mutable Reader&) -> usize:
    can Memory.Allocate, Abort.Panic:
        text: view[u8] = bytes_of(reader.owned)
        note(reader)
        return text[0].usize()
`
	grows := strings.Replace(counts, "reader.count <- 1", "reader.owned.push(65.u8())", 1)
	refusals := updateMatchesFreshAnalysis(t, counts, grows, counts, grows)
	if refusals[0] != 0 || refusals[1] == 0 || refusals[2] != 0 {
		t.Fatalf("refusals by version: %v", refusals)
	}
}

// A view that a callee may return ends when the storage it could come from is written.
func TestRetainedCallersFollowWhatACalleeReturns(t *testing.T) {
	const lends = `struct Reader:
    owned: mutable darray[u8]

def bytes_if_any(owned: darray[u8]&) -> view[u8]?:
    return null if owned.count == 0
    return owned[0..<owned.count]

def bytes_or(owned: darray[u8]&, other: view[u8]) -> view[u8]:
    return get bytes_if_any(owned) else other

def first(reader: mutable Reader&, other: view[u8]) -> usize:
    can Memory.Allocate, Abort.Panic:
        text: view[u8] = bytes_or(reader.owned, other)
        reader.owned.push(4)
        return text[1].usize()
`
	nothing := strings.Replace(lends, "return owned[0..<owned.count]", "return null", 1)
	refusals := updateMatchesFreshAnalysis(t, nothing, lends, nothing, lends)
	if refusals[0] != 0 || refusals[1] == 0 || refusals[2] != 0 || refusals[3] == 0 {
		t.Fatalf("refusals by version: %v", refusals)
	}
}

// A member of an impl keeps the impl's names when it is analyzed again for a changed callee.
func TestRetainedCallersInAnImplKeepItsNames(t *testing.T) {
	const program = `def differences(values: view[f64], target: mutable view[f64]) -> bool:
    for index in 0..<target.len |target| -> true:
        target[index] <-
            sample = values[index:index + 1]
            sample[0] - target[index]

protocol Estimator:
    def estimate(self: mutable Self&, values: view[f64], target: mutable view[f64]) -> bool can Abort.Panic

struct Filter:
    state: mutable i32

struct Kept[T]:
    held: T

impl Estimator for Filter:
    def estimate(self: mutable Self&, values: view[f64], target: mutable view[f64]) -> bool can Abort.Panic:
        same: Self& = self
        _ = same
        differences(values, target)

impl[T] Estimator for Kept[T]:
    def estimate(self: mutable Self&, values: view[f64], target: mutable view[f64]) -> bool can Abort.Panic:
        held: T& = self.held
        _ = held
        differences(values, target)
`
	other := strings.Replace(program, "sample = values[", "sample = target[", 1)
	refusals := updateMatchesFreshAnalysis(t, program, other, program)
	if refusals[0] != 0 || refusals[1] != 0 {
		t.Fatalf("refusals by version: %v", refusals)
	}
}
