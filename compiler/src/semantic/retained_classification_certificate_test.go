//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

const retainedClassificationFixture = `packed enum Expr:
    Int(value: i64)
    Pair(left: Expr, right: Expr)

def observe(node: Expr) -> i64:
    return 0

def work() -> i64:
    region r(4096):
        node: Expr = new[auto] Expr.Int(7)
        value: i64 = 0
        return value

def main() -> i64:
    return work()
`

func TestRetainedFollowsBodyStoreClassificationChange(t *testing.T) {
	enableRetainedFastPrepareForTest(t)
	options := AnalyzeOptions{}
	initial, state := AnalyzeRetained(retainedParse(t, retainedClassificationFixture), retainedParse(t, retainedClassificationFixture), []byte(retainedClassificationFixture), options)
	if len(initial.Errors()) != 0 {
		t.Fatal(initial.Errors())
	}
	state = reloadRetainedFastPrepareForTest(t, state)
	changed := strings.Replace(retainedClassificationFixture, "value: i64 = 0", "value: i64 = observe(node)", 1)
	second := strings.Replace(changed, "return work()", "return work() + 0", 1)
	for _, source := range []string{changed, second, retainedClassificationFixture} {
		warm, err := state.Update(retainedParse(t, source), retainedParse(t, source), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		cold := AnalyzeWithOptions(retainedParse(t, source), options)
		if retainedDiagnostics(warm) != retainedDiagnostics(cold) {
			t.Fatalf("a changed store need changed diagnostics: warm=%s cold=%s", retainedDiagnostics(warm), retainedDiagnostics(cold))
		}
		assertSameDeclarations(t, cold, warm)
	}
}

func TestRetainedScratchBodyEditPreservesLeaseWhenClassificationUnchanged(t *testing.T) {
	enableRetainedFastPrepareForTest(t)
	const pure = `
def pure_a(value: i64) -> i64:
    return value

def pure_b(value: i64) -> i64:
    return value

def calculate() -> i64:
    return pure_a(1)
`
	before := retainedClassificationFixture + pure
	_, state := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
	state = reloadRetainedFastPrepareForTest(t, state)
	changed := strings.Replace(before, "return pure_a(1)", "return pure_b(1)", 1)
	warm, err := state.Update(retainedParse(t, changed), retainedParse(t, changed), []byte(changed))
	if err != nil {
		t.Fatal(err)
	}
	if state.LastStats.FastPrepared || !strings.Contains(state.LastStats.FastDeclined, "declaration-level facts") || state.fastPrepareInvalidated != "" {
		t.Fatalf("unchanged-classification scratch edit lost its lease: %+v lease=%q", state.LastStats, state.fastPrepareInvalidated)
	}
	cold := AnalyzeWithOptions(retainedParse(t, changed), AnalyzeOptions{})
	if retainedDiagnostics(warm) != retainedDiagnostics(cold) {
		t.Fatal("control scratch diagnostics differ")
	}
	assertRetainedCanonicalLiveResultParity(t, cold, warm)
	state = reloadRetainedFastPrepareForTest(t, state)
	next := strings.Replace(changed, "return pure_b(1)", "return pure_b(2)", 1)
	warm, err = state.Update(retainedParse(t, next), retainedParse(t, next), []byte(next))
	if err != nil {
		t.Fatal(err)
	}
	if !state.LastStats.FastPrepared {
		t.Fatalf("unchanged classification unnecessarily disabled fast path: %+v", state.LastStats)
	}
	cold = AnalyzeWithOptions(retainedParse(t, next), AnalyzeOptions{})
	if retainedDiagnostics(warm) != retainedDiagnostics(cold) {
		t.Fatal("control fast diagnostics differ")
	}
	assertRetainedCanonicalLiveResultParity(t, cold, warm)
}
