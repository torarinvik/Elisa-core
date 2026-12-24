package semantic

import "testing"

// A function that moves past others, or to another file of its module, is declared again at its
// new place. The others keep their analysis.
func TestAnUpdateFollowsMovedFunctions(t *testing.T) {
	const begin = "#line 1 a.elisa\nmodule Numbers:\n    public:\n"
	const one = "        def one() -> i64:\n            1\n\n"
	const two = "        def two(x: i64) -> i64 can[Console.Format]:\n            one() + x\n\n"
	const three = "        def three() -> i64 can[Console.Format]:\n            two(1) + LIMIT\n\n"
	const limit = "        const LIMIT: i64 = 7\n\n"
	const other = "#line 1 b.elisa\nextend Numbers:\n    public:\n"
	const four = "        def four() -> i64:\n            4\n\n"
	const changed = "        def two(x: i64, y: i64 = 3) -> i64:\n            one() + x + y\n\n"
	const plain = "        def three() -> i64:\n            two(1) + LIMIT\n\n"
	const end = "#line 1 main.elisa\ndef main() -> int:\n    (Numbers::three() + Numbers::four()).int()\n"
	retained := retainedUpdatesAgreeWithFreshAnalyses(t,
		begin+one+two+three+limit+other+four+end,
		begin+two+one+three+limit+other+four+end,
		begin+one+three+limit+two+other+four+end,
		begin+one+three+limit+other+two+four+end,
		begin+one+limit+other+four+three+two+end,
		begin+one+changed+limit+other+four+plain+end,
		begin+limit+other+four+plain+changed+one+end)
	if retained.LastStats.Changed > 4 {
		t.Errorf("analyzed %d functions again", retained.LastStats.Changed)
	}
}

// A struct with a new field may take a type for it that the same edit adds.
func TestAnUpdateFollowsAStructThatNamesANewOne(t *testing.T) {
	const old = "#line 1 a.elisa\nstruct Table:\n    count: i64\n\n"
	const row = "struct Row:\n    left: i64\n    right: i64 = 2\n\n"
	const listed = "#line 1 a.elisa\nstruct Table:\n    count: i64\n    row: Row = Row{left: 1}\n\n"
	const reads = "def read(table: Table&) -> i64:\n    table.count\n\n"
	const readsRow = "def read(table: Table&) -> i64:\n    table.count + table.row.right\n\n"
	const wrong = "def read(table: Table&) -> i64:\n    table.count + table.row.middle\n\n"
	const end = "def main() -> int:\n    0\n"
	retainedUpdatesAgreeWithFreshAnalyses(t,
		old+reads+end,
		listed+row+readsRow+end,
		listed+row+wrong+end,
		old+reads+end,
		row+listed+readsRow+end)
}
