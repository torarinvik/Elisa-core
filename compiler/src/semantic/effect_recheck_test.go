package semantic

import (
	"strings"
	"testing"
)

// The effects of the whole program decide whether a function may be passed on as a value:
// not the order of the declarations, nor the number of workers, nor what an update
// analyzed before. However the function is spelled and whatever stands between, a fresh
// analysis reports the same with any number of workers, and an update replays the edit
// and reports what a fresh analysis does.
func TestFunctionValuesHaveTheEffectsOfTheWholeProgram(t *testing.T) {
	const raw = "def raw_read(x: i64) -> i64 can[Unsafe.UncheckedIndex]:\n    x + 1\n\n"
	const apply = "def apply(f: fn(i64) -> i64, x: i64) -> i64:\n    f(x)\n\n"
	const worker = "def worker(x: i64) -> i64:\n    raw_read(x)\n\n"
	const module = "module Work:\n    def worker(x: i64) -> i64:\n        raw_read(x)\n\n"
	for _, test := range []struct {
		name, source string
		refused      bool // while worker has the effect
	}{
		{"call", raw + worker + "def main() -> i64:\n    worker(1)\n", false},
		{"local of the same name", raw + worker + "def other(x: i64) -> i64:\n    worker: i64 = x + 1\n    worker * 2\n\ndef main() -> i64:\n    other(1)\n", false},
		{"call with type arguments", raw + "def worker[T](x: i64, kept: T) -> i64:\n    raw_read(x)\n\ndef main() -> i64:\n    worker[i64](1, 2)\n", false},
		{"call with inferred type arguments", raw + "def worker[T](x: i64, kept: T) -> i64:\n    raw_read(x)\n\ndef main() -> i64:\n    worker(1, 2)\n", false},
		{"value", raw + apply + worker + "def main() -> i64:\n    apply(worker, 1)\n", true},
		{"value from a module", raw + apply + module + "def main() -> i64:\n    apply(Work::worker, 1)\n", true},
		{"value inside its module", raw + apply + module + "    def first() -> i64:\n        apply(worker, 1)\n\ndef main() -> i64:\n    Work::first()\n", true},
		{"value through a local", raw + apply + worker + "def main() -> i64:\n    chosen = worker\n    apply(chosen, 1)\n", true},
		{"value through a constant", raw + apply + worker + "const CHOSEN: fn(i64) -> i64 = worker\n\ndef main() -> i64:\n    apply(CHOSEN, 1)\n", true},
		{"value through a global", raw + apply + worker + "global chosen: fn(i64) -> i64 = worker\n\ndef main() -> i64:\n    1\n", true},
		{"value of an unedited caller", raw + apply + worker + "def between(x: i64) -> i64:\n    worker(x)\n\ndef main() -> i64:\n    apply(between, 1)\n", true},
		{"value declared after its user", raw + apply + "def main() -> i64:\n    apply(worker, 1)\n\n" + worker, true},
		{"value in a cycle of calls", raw + apply + "def main() -> i64:\n    first(1)\n\ndef first(x: i64) -> i64:\n    return 0 if x > 3\n    apply(second, x)\n\ndef second(x: i64) -> i64:\n    first(x + 1) + worker(x)\n\n" + worker, true},
		{"value with the effect of another callee", raw + apply + worker + "def between(x: i64) -> i64:\n    worker(x) + raw_read(x)\n\ndef main() -> i64:\n    apply(between, 1)\n", true},
	} {
		message := "expects fn(i64) -> i64, got fn(i64) -> i64 can[Unsafe]"
		checkEffectsOfTheWholeProgram(t, test.name, test.source, "    raw_read(x)\n", "    x + 7\n", message, test.refused, AnalyzeOptions{})
	}
}

// A promise about effects is judged by the effects of the whole program too, and so is a
// proof that takes two calls with the same arguments for equal.
func TestPromisesAndProofsRestOnTheEffectsOfTheWholeProgram(t *testing.T) {
	const tell = "def tell(x: i64) -> i64 can[Console.Format]:\n    x + 1\n\n"
	const take = "def take(x: i64) -> i64 can[Memory.Allocate]:\n    x + 1\n\n"
	const noisy = "def noisy(x: i64) -> i64:\n    tell(x)\n\n"
	const grown = "def grown(x: i64) -> i64:\n    take(x)\n\n"
	const count = "    can Global{Read,Write}:\n        ticks <- ticks + 1\n        return ticks\n"
	const ticks = "global mutable ticks: i64 = 0\n\ndef needs_zero(x: i64) -> i64:\n    requires x == 0\n    x\n\n"
	const tick = "def tick() -> i64:\n" + count + "\n"
	const main = "def main() -> i64:\n    used(1)\n\n"
	for _, test := range []struct {
		name, shared, callee, user, loud, quiet, message string
	}{
		{"hot", take, grown, "@hot\ndef used(x: i64) -> i64:\n    grown(x)\n\n", "    take(x)\n", "    x + 7\n", "@hot function"},
		{"noalloc", take, grown, "@noalloc\ndef used(x: i64) -> i64:\n    grown(x)\n\n", "    take(x)\n", "    x + 7\n", "@noalloc function"},
		{"ensure", tell, noisy, "def used(x: i64) -> i64:\n    ensure result == noisy(x)\n    noisy(x)\n\n", "    tell(x)\n", "    x + 7\n", "ensure clause must be pure"},
		{"requires", tell, noisy, "def used(x: i64) -> i64:\n    requires noisy(x) > 0\n    x\n\n", "    tell(x)\n", "    x + 7\n", "requires clause must be pure"},
		{"assert", tell, noisy, "def used(x: i64) -> i64:\n    assert noisy(x) > 0\n    x\n\n", "    tell(x)\n", "    x + 7\n", "assert condition must be pure"},
		{"equal calls", ticks, tick, "def used(x: i64) -> i64:\n    can Global{Read,Write}:\n        return needs_zero(tick() - tick())\n\n", count, "    7\n", "could not be proven statically"},
	} {
		for order, source := range map[string]string{
			"declared before its use": test.shared + test.callee + test.user + main,
			"declared after its use":  test.shared + test.user + main + test.callee,
		} {
			checkEffectsOfTheWholeProgram(t, test.name+", "+order, source, test.loud, test.quiet, test.message, true, AnalyzeOptions{EnableSMT: test.callee == tick, EnforceStrictProofs: test.callee == tick})
		}
	}
}

// checkEffectsOfTheWholeProgram analyzes source and the same program with loud replaced
// by quiet. Any number of workers, and an update by that edit in either direction, must
// report what a fresh analysis with one worker does. The message comes from the effect; it
// is reported for source if refused.
func checkEffectsOfTheWholeProgram(t *testing.T, name, source, loud, quiet, message string, refused bool, options AnalyzeOptions) {
	t.Helper()
	without := strings.Replace(source, loud, quiet, 1)
	if without == source {
		t.Fatal("edit did not apply")
	}
	t.Setenv("ELISA_PARALLEL_BODIES", "0")
	fresh := map[string]string{}
	for _, current := range []string{without, source} {
		fresh[current] = retainedDiagnostics(AnalyzeWithOptions(retainedParse(t, current), options))
	}
	if reported := strings.Contains(fresh[source], message); reported != refused {
		t.Errorf("%s: reported %v, want %v:\n%s", name, reported, refused, fresh[source])
	}
	if refused && fresh[without] == fresh[source] {
		t.Errorf("%s: the effect makes no difference:\n%s", name, fresh[without])
	}
	for _, workers := range []string{"0", "4"} {
		t.Run(name+"/workers "+workers, func(t *testing.T) {
			t.Setenv("ELISA_PARALLEL_BODIES", workers)
			for _, edit := range [][2]string{{without, source}, {source, without}} {
				first, state := AnalyzeRetained(retainedParse(t, edit[0]), retainedParse(t, edit[0]), []byte(edit[0]), options)
				if got := retainedDiagnostics(first); got != fresh[edit[0]] {
					t.Fatalf("%s workers report:\n%s\none worker reports:\n%s", workers, got, fresh[edit[0]])
				}
				for step, current := range []string{edit[1], edit[0], edit[1]} {
					warm, err := state.Update(retainedParse(t, current), retainedParse(t, current), []byte(current))
					if err != nil {
						t.Fatalf("step %d fell back: %v", step, err)
					}
					if got := retainedDiagnostics(warm); got != fresh[current] {
						t.Fatalf("step %d is stale:\nretained:\n%s\nfresh:\n%s", step, got, fresh[current])
					}
				}
			}
		})
	}
}

// A body that is analyzed again keeps one place in what the analysis lists: a test would
// run twice, and a call would count twice in the report of preconditions.
func TestBodiesAnalyzedAgainAreListedOnce(t *testing.T) {
	const shared = "def tell(x: i64) -> i64 can[Console.Format]:\n    x + 1\n\ndef above(x: i64) -> i64:\n    requires x > 0\n    x\n\n"
	const user = "@test\ndef checked() -> void:\n    assert noisy(1) > 0\n    _ = above(noisy(1))\n    _ = above(3)\n\n"
	const noisy = "def noisy(x: i64) -> i64:\n    tell(x)\n\n"
	options := AnalyzeOptions{RequiresReport: true}
	before := AnalyzeWithOptions(retainedParse(t, shared+noisy+user), options)
	after := AnalyzeWithOptions(retainedParse(t, shared+user+noisy), options)
	if len(before.AnnotatedFuncs) != 1 || len(after.AnnotatedFuncs) != 1 {
		t.Errorf("tests listed: %d and %d, want 1 and 1", len(before.AnnotatedFuncs), len(after.AnnotatedFuncs))
	}
	if len(before.RequiresReport) != 1 || len(after.RequiresReport) != 1 {
		t.Fatalf("preconditions reported: %+v and %+v", before.RequiresReport, after.RequiresReport)
	}
	first, second := before.RequiresReport[0], after.RequiresReport[0]
	if first.Provable+first.Unprovable != 2 || first.Provable != second.Provable || first.Unprovable != second.Unprovable || len(first.UnprovableSites) != len(second.UnprovableSites) {
		t.Errorf("calls counted: %+v and %+v", first, second)
	}
}

// A body that is analyzed again, in one analysis or in an update, reports its deprecated forms
// again, once.
func TestBodiesAnalyzedAgainKeepTheirDeprecatedForms(t *testing.T) {
	const shared = "struct Box:\n    value: i64\n\ndef tell(x: i64) -> i64 can[Console.Format]:\n    x + 1\n\n"
	const user = "@test\ndef checked() -> void:\n    box: Box& = new[auto] Box{value: 7}\n    assert noisy(box.value) > 0\n\n"
	const noisy = "def noisy(x: i64) -> i64:\n    tell(x)\n\n"
	count := func(result *Result) int {
		return strings.Count(retainedDiagnostics(result), "`new[auto]` is deprecated")
	}
	before := shared + noisy + user
	if first, second := count(AnalyzeWithOptions(retainedParse(t, before), AnalyzeOptions{})), count(AnalyzeWithOptions(retainedParse(t, shared+user+noisy), AnalyzeOptions{})); first != 1 || second != 1 {
		t.Errorf("deprecated forms reported: %d and %d, want 1 and 1", first, second)
	}
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
	for _, edited := range []string{strings.Replace(before, "value: 7", "value: 8", 1), strings.Replace(before, "    tell(x)", "    x + 2", 1), before} {
		updated, err := retained.Update(retainedParse(t, edited), retainedParse(t, edited), []byte(edited))
		if err != nil {
			t.Fatal(err)
		}
		if got := count(updated); got != 1 {
			t.Errorf("an update reports the deprecated form %d times", got)
		}
	}
}
