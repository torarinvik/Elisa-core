package semantic

import (
	"strings"
	"testing"
)

const nurseryRaceMessage = "races with that worker"

func nurseryRaceErrors(t *testing.T, name, body string) string {
	t.Helper()
	result := analyzeTreeTestSourceWithSemanticErrors(t, name, nurseryViewPrelude+`
def main() -> i64:
    can Parallel, Memory.Allocate, Abort.Panic:
`+body+`
        return 0
`)
	return strings.Join(result.Errors(), "\n")
}

// A worker reads the view's backing until the nursery joins, so writing an element after the
// submit, inside the nursery, races with it.
func TestNurseryWriteToBorrowedStorageAfterSubmitIsRejected(t *testing.T) {
	got := nurseryRaceErrors(t, "nursery_race_after.elisa", `        buf: mutable darray[u8] = [65.u8(), 66.u8()]
        v: sview = buf.as_sview()
        nursery workers(2):
            submit first(v)
            buf[0] <- 67.u8()
`)
	if !strings.Contains(got, `"buf" is read by a worker submitted at line`) || !strings.Contains(got, nurseryRaceMessage) {
		t.Fatalf("expected the write after the submit to be reported as a race, got:\n%s", got)
	}
}

// The loop's next pass writes while the worker an earlier pass submitted still reads.
func TestNurseryWriteBeforeSubmitInTheSameLoopIsRejected(t *testing.T) {
	got := nurseryRaceErrors(t, "nursery_race_loop.elisa", `        buf: mutable darray[u8] = [65.u8(), 66.u8()]
        v: sview = buf.as_sview()
        nursery workers(2):
            for i in 0..<4:
                buf[0] <- 67.u8()
                submit first(v)
`)
	if !strings.Contains(got, nurseryRaceMessage) {
		t.Fatalf("expected the write in the submitting loop to be reported as a race, got:\n%s", got)
	}
}

// Storage declared in the loop body is new on every pass, so a later pass writes storage of its own.
func TestNurseryWriteToStorageDeclaredInTheSubmittingLoopIsNotARace(t *testing.T) {
	got := nurseryRaceErrors(t, "nursery_race_per_pass.elisa", `        nursery workers(2):
            for i in 0..<4:
                buf: mutable darray[u8] = [65.u8()]
                buf[0] <- 66.u8()
                v: sview = buf.as_sview()
                submit first(v)
`)
	if strings.Contains(got, nurseryRaceMessage) {
		t.Fatalf("a binding declared in the submitting loop must not race with an earlier pass, got:\n%s", got)
	}
}

func TestNurseryWritesOutsideTheWorkersLifetimeAreAccepted(t *testing.T) {
	got := nurseryRaceErrors(t, "nursery_race_ok.elisa", `        buf: mutable darray[u8] = [65.u8(), 66.u8()]
        other: mutable darray[u8] = [65.u8()]
        buf[1] <- 68.u8()
        v: sview = buf.as_sview()
        nursery workers(2):
            other[0] <- 69.u8()
            submit first(v)
            other[0] <- 70.u8()
        buf[0] <- 67.u8()
`)
	if strings.Contains(got, nurseryRaceMessage) {
		t.Fatalf("writes before the nursery, to unshared storage, or after the join must not be races, got:\n%s", got)
	}
}
