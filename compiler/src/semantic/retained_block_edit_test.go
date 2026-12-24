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
