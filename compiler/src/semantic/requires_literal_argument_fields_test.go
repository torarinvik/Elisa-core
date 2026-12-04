package semantic

import (
	"strings"
	"testing"
)

func countProofs(result *Result, outcome ProofOutcome, subject string) int {
	count := 0
	for _, fact := range result.ProofReport {
		if fact.Outcome == outcome && strings.Contains(fact.Subject, subject) {
			count++
		}
	}
	return count
}

// A precondition on a field of a named-tuple parameter reads the element the call's literal
// gives that field, so a loop's range over that element proves it.
func TestRequiresOnANamedTupleFieldReadsTheLiteralsElement(t *testing.T) {
	result := analyzeTreeTestSource(t, "requires_named_tuple_field.elisa", `
def retry_round(retry: (block: i32, round: u32)) -> i32:
    requires retry.round > 0
    retry.block + retry.round.i32()

def retried(block: i32) -> i32:
    for round in 1..<5 |ran: i32 = 1| -> ran:
        ran <- retry_round((block: block, round: round))
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis, got: %v", errs)
	}
	if proven := countProofs(result, ProofProvenLinear, "precondition of retry_round"); proven != 1 {
		t.Fatalf("expected the precondition proven from the loop's range, got %d: %+v", proven, result.ProofReport)
	}
}

// The same holds for a field of a struct literal argument.
func TestRequiresOnAStructFieldReadsTheLiteralsArgument(t *testing.T) {
	result := analyzeTreeTestSource(t, "requires_struct_literal_field.elisa", `
struct Window:
    start: i32
    count: i32

def first_of(window: Window) -> i32:
    requires window.count > 0
    window.start

def run(start: i32) -> i32:
    count: i32 = 4
    first_of(Window{start: start, count: count})
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis, got: %v", errs)
	}
	if proven := countProofs(result, ProofProvenLinear, "precondition of first_of"); proven != 1 {
		t.Fatalf("expected the precondition proven from the literal's argument, got %d: %+v", proven, result.ProofReport)
	}
}

// A literal whose element always breaks the precondition is refused, as a direct argument is.
func TestRequiresOnALiteralFieldIsRefutedByItsElement(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "requires_named_tuple_field_refuted.elisa", `
def retry_round(retry: (block: i32, round: u32)) -> i32:
    requires retry.round > 0
    retry.block + retry.round.i32()

def never(block: i32) -> i32:
    retry_round((block: block, round: 0))
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, `precondition of "retry_round" is violated`) {
		t.Fatalf("expected the precondition refuted by the literal's element, got: %s", all)
	}
}

// A field the clause reads from an argument that is not a literal still goes through the
// argument, as before.
func TestRequiresOnAFieldOfANamedArgumentIsUnchanged(t *testing.T) {
	result := analyzeTreeTestSource(t, "requires_named_tuple_argument.elisa", `
def retry_round(retry: (block: i32, round: u32)) -> i32:
    requires retry.round > 0
    retry.block + retry.round.i32()

def passed_on(retry: (block: i32, round: u32)) -> i32:
    requires retry.round > 0
    retry_round(retry)
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis, got: %v", errs)
	}
}
