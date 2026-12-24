//go:build cgo

package semantic

import "testing"

// A new file adds an `extend` block to a module, and a deleted one takes it away, wherever the
// file is included among the others.
func TestAnUpdateFollowsNewAndDeletedFiles(t *testing.T) {
	const first = "#line 1 numbers.elisa\nmodule Numbers:\n    public:\n        def one() -> i64:\n            1\n\nmodule Words:\n    public:\n        def length(text: sview) -> i64:\n            text.len\n\n"
	const early = "#line 1 early.elisa\nextend Numbers:\n    private:\n        const STEP: i64 = 2\n\n        struct Pair:\n            left: i64\n            right: i64\n\n    public:\n        def three() -> i64:\n            pair: Pair = Pair{left: one(), right: STEP}\n            pair.left + pair.right\n\n"
	const between = "#line 1 between.elisa\nextend Numbers:\n    using Words\n\n    public:\n        def measured(text: sview) -> i64:\n            length(text) + one()\n\n"
	const more = "#line 1 more.elisa\nextend Numbers:\n    public:\n        def two() -> i64:\n            one() + one()\n\n        def four() -> i64:\n            two() + two()\n\n"
	const last = "#line 1 main.elisa\ndef main() -> int:\n    Numbers::two().int()\n"
	const both = "#line 1 main.elisa\ndef main() -> int:\n    (Numbers::three() + Numbers::measured(\"abc\")).int()\n"
	retained := retainedUpdatesAgreeWithFreshAnalyses(t,
		first+more+last,
		first+early+more+last,
		first+early+between+more+last,
		first+early+between+more+both,
		first+early+between+both,
		first+early+between+more+both,
		first+early+between+more+last,
		first+more+last)
	if retained.LastStats.Removed != 2 {
		t.Fatalf("the last step deletes two files with a function each: %+v", retained.LastStats)
	}
}

// A new file whose block no module takes up is an error, which an update must not lose.
func TestAnUpdateReportsANewFileWithoutItsModule(t *testing.T) {
	const before = "#line 1 main.elisa\nmodule Numbers:\n    public:\n        def one() -> i64:\n            1\n\ndef main() -> int:\n    Numbers::one().int()\n"
	const after = before + "\n#line 1 more.elisa\nextend Missing:\n    public:\n        def two() -> i64:\n            2\n"
	options := AnalyzeOptions{}
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), options)
	fresh := AnalyzeWithOptions(retainedParse(t, after), options)
	want := retainedDiagnostics(fresh)
	if want == "" {
		t.Fatal("a fresh analysis accepts a block without its module")
	}
	updated, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after))
	if err == nil && retainedDiagnostics(updated) != want {
		t.Fatalf("the update reports\n%s\na fresh analysis reports\n%s", retainedDiagnostics(updated), want)
	}
}

// A new file may bring a module of its own, and a module inside another. Functions that write
// its name read it from then on, and no longer once the file is gone.
func TestAnUpdateFollowsNewAndDeletedModules(t *testing.T) {
	const first = "#line 1 numbers.elisa\nmodule Numbers:\n    public:\n        def one() -> i64:\n            1\n\n"
	const own = "#line 1 rates.elisa\nmodule Rates:\n    public:\n        const STEP: i64 = 3\n\n        struct Pair:\n            left: i64\n            right: i64\n\n        def twice(value: i64) -> i64:\n            pair: Pair = Pair{left: value, right: value}\n            pair.left + pair.right\n\n        module Inner:\n            public:\n                def step() -> i64:\n                    STEP\n\n"
	const inside = "#line 1 more.elisa\nextend Numbers:\n    public:\n        module Rates:\n            public:\n                def twice(value: i64) -> i64:\n                    value * 200\n\n"
	const user = "#line 1 use.elisa\nextend Numbers:\n    using Rates\n\n    public:\n        def used() -> i64:\n            twice(one())\n\n"
	const calls = "#line 1 call.elisa\nextend Numbers:\n    public:\n        def called() -> i64:\n            Rates::twice(one())\n\n"
	const plain = "#line 1 main.elisa\ndef main() -> int:\n    Numbers::one().int()\n"
	const reads = "#line 1 main.elisa\ndef main() -> int:\n    (Rates::twice(2) + Rates::Inner::step()).int()\n"
	retainedUpdatesAgreeWithFreshAnalyses(t,
		first+plain,
		first+own+plain,
		first+own+reads,
		first+own+user+reads,
		first+own+plain,
		first+plain,
		first+own+calls+plain,
		first+calls+plain,
		first+own+calls+plain,
		first+own+inside+calls+plain,
		first+own+calls+plain)
}

// A signature that writes the name of a new module may read it, which only a full analysis settles.
func TestAnUpdateRefusesAModuleThatASignatureNames(t *testing.T) {
	const before = "#line 1 main.elisa\nmodule Numbers:\n    public:\n        def one(Rates: i64) -> i64:\n            Rates\n\ndef main() -> int:\n    Numbers::one(1).int()\n"
	const after = "#line 1 rates.elisa\nmodule Rates:\n    public:\n        def two() -> i64:\n            2\n\n" + before
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
	if _, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after)); err == nil {
		t.Fatal("the update follows a module that a signature names")
	}
	if retained.a.declaredModules["Rates"] {
		t.Fatal("a refused update leaves its module behind")
	}
}
