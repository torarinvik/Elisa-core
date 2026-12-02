package semantic

import (
	"strings"
	"testing"
)

const retainedRowUserSource = `def raw_read(x: i64) -> i64 can[Unsafe.UncheckedIndex]:
    x + 1

def worker(x: i64) -> i64:
    raw_read(x)

def apply(f: fn(i64) -> i64, x: i64) -> i64:
    f(x)

def main() -> i64:
    apply(worker, 1)
`

// An edit that changes a function's effect row must not leave an unedited body
// with the diagnostics it had when it read the old row: here main passes worker
// as a value, and whether that type-checks depends on worker's row.
func TestRetainedUpdateRechecksBodiesThatReadAChangedRow(t *testing.T) {
	t.Setenv("ELISA_PARALLEL_BODIES", "0")
	vouched := strings.Replace(retainedRowUserSource, "    raw_read(x)\n", "    trusted Unsafe.UncheckedIndex:\n        return raw_read(x)\n", 1)
	if vouched == retainedRowUserSource {
		t.Fatal("edit did not apply")
	}
	_, state := AnalyzeRetained(retainedParse(t, retainedRowUserSource), retainedParse(t, retainedRowUserSource), []byte(retainedRowUserSource), AnalyzeOptions{})
	for step, current := range []string{vouched, retainedRowUserSource, vouched} {
		cold := AnalyzeWithOptions(retainedParse(t, current), AnalyzeOptions{})
		wantMismatch := current == retainedRowUserSource
		if strings.Contains(retainedDiagnostics(cold), "argument 1 to \"apply\"") != wantMismatch {
			t.Fatalf("cold oracle has the wrong outcome at revision %d: %s", step, retainedDiagnostics(cold))
		}
		warm, err := state.Update(retainedParse(t, current), retainedParse(t, current), []byte(current))
		if err != nil {
			if !strings.Contains(err.Error(), "changed effect row") {
				t.Fatalf("revision %d fell back for another reason: %v", step, err)
			}
			_, state = AnalyzeRetained(retainedParse(t, current), retainedParse(t, current), []byte(current), AnalyzeOptions{})
			continue
		}
		if got, want := retainedDiagnostics(warm), retainedDiagnostics(cold); got != want {
			t.Fatalf("retained diagnostics are stale at revision %d:\nretained: %s\ncold: %s", step, got, want)
		}
	}
}
