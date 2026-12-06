package semantic

import (
	"strings"
	"testing"
)

// A nursery opened inside a loop is reported by the header the program wrote. Its pool's
// generated name ends in a NUL byte and must not reach the message.
func TestNurseryInLoopChurnWarningNamesTheNursery(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "nursery_churn.elisa", nurseryViewPrelude+`
def main() -> i64:
    can Parallel, Memory.Allocate, Abort.Panic:
        buf: mutable darray[u8] = [65.u8()]
        for i in 0..<4:
            nursery workers(2):
                submit first(buf.as_sview())
        return 0
`)
	all := strings.Join(append(result.Errors(), result.Warnings()...), "\n")
	if strings.Contains(all, "\x00") {
		t.Fatalf("a nursery diagnostic contains a NUL byte:\n%q", all)
	}
	if !strings.Contains(all, "`nursery` creates a thread pool on every iteration") {
		t.Fatalf("expected the churn warning to name the nursery, got:\n%s", all)
	}
}

// `nursery on(pool):` borrows a pool, so it creates none per iteration.
func TestBorrowedNurseryInLoopIsNotPoolChurn(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "borrowed_nursery_churn.elisa", nurseryViewPrelude+`
def main() -> i64:
    can Parallel, Memory.Allocate, Abort.Panic:
        buf: mutable darray[u8] = [65.u8()]
        shared: mutable ThreadPool = pool_new(2)
        for i in 0..<4:
            nursery on(shared):
                submit first(buf.as_sview())
        return 0
`)
	all := strings.Join(append(result.Errors(), result.Warnings()...), "\n")
	if strings.Contains(all, "creates a thread pool on every iteration") {
		t.Fatalf("a borrowed nursery creates no pool, got:\n%s", all)
	}
}
