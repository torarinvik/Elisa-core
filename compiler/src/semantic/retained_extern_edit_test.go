package semantic

import "testing"

// A new extern is declared like a new global: only what writes its name is analyzed again.
func TestAnUpdateFollowsNewAndDeletedExterns(t *testing.T) {
	const begin = "#line 1 main.elisa\nextern first_value(number: i64) -> i64\n"
	const second = "@link_name(\"second_symbol\")\nextern second_value(number: i64) -> i64 can[Blocking.IO]\n"
	const module = "\nmodule Files:\n"
	const inner = "    extern opened(path: cstr) -> i32 can[Blocking.IO]\n"
	const closed = "    extern closed(file: i32) -> i32 can[Blocking.IO]\n\n"
	const plain = "    public:\n        def tried() -> i32 can[Blocking.IO]:\n            closed(1)\n\n"
	const opens = "    public:\n        def tried() -> i32 can[Blocking.IO]:\n            closed(opened(\"a\"))\n\n"
	const end = "def main() -> int:\n    first_value(1).int()\n"
	const calls = "def main() -> int can[Blocking.IO]:\n    (first_value(1) + second_value(2)).int()\n"
	const wrong = "def main() -> int:\n    (first_value(1) + second_value(2)).int()\n"
	retainedUpdatesAgreeWithFreshAnalyses(t,
		begin+module+closed+plain+end,
		begin+second+module+closed+plain+end,
		begin+second+module+closed+plain+calls,
		begin+second+module+closed+plain+wrong,
		begin+second+module+inner+closed+opens+calls,
		begin+module+inner+closed+opens+end,
		begin+second+module+closed+plain+end,
		begin+module+closed+plain+wrong,
		begin+second+module+closed+plain+wrong)
}

// Two externs of one native symbol share a signature, so neither can go alone.
func TestAnUpdateRefusesToRemoveAnExternOfASharedSymbol(t *testing.T) {
	const kept = "#line 1 main.elisa\n@link_name(\"shared_symbol\")\nextern first_value(number: i64) -> i64\n"
	const gone = "@link_name(\"shared_symbol\")\nextern second_value(number: i64) -> i64\n"
	const end = "\ndef main() -> int:\n    first_value(1).int()\n"
	before, after := kept+gone+end, kept+end
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
	if _, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after)); err == nil {
		t.Fatal("the update removes one of two externs of a symbol")
	}
}
