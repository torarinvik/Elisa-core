package semantic

import "testing"

// New enums are declared like new structs, and an edited struct may take one for a field.
func TestAnUpdateFollowsNewEnums(t *testing.T) {
	const begin = "#line 1 a.elisa\nmodule Paint:\n    public:\n"
	const color = "        const enum Color of u8:\n            Red\n            Green = 5\n            Blue\n\n"
	const shape = "        enum Shape:\n            Point\n            Circle(radius: f64, color: Color)\n            Square(side: Side)\n\n"
	const side = "        struct Side:\n            length: i64\n\n"
	const table = "        struct Table:\n            count: i64\n\n"
	const colored = "        struct Table:\n            count: i64\n            color: Color = Color.Green\n\n"
	const count = "        def count(table: Table&) -> i64:\n            table.count\n\n"
	const mixed = "        def count(table: Table&) -> i64:\n            return 1 if table.color == Color.Blue\n            table.count\n\n"
	const radius = "        def radius(shape: Shape) -> f64:\n            match shape:\n                Shape.Point: 0.0\n                Shape.Circle(radius, _): radius\n                Shape.Square(side): side.length.f64()\n\n"
	const partial = "        def radius(shape: Shape) -> f64:\n            match shape:\n                Shape.Point: 0.0\n                Shape.Circle(radius, _): radius\n\n"
	const end = "def main() -> int:\n    0\n"
	retainedUpdatesAgreeWithFreshAnalyses(t,
		begin+table+count+end,
		begin+color+table+count+end,
		begin+color+shape+side+table+count+end,
		begin+color+shape+side+colored+mixed+radius+end,
		begin+color+shape+side+colored+mixed+partial+end)
	retainedUpdatesAgreeWithFreshAnalyses(t,
		begin+table+count+end,
		begin+shape+colored+side+color+mixed+partial+end)
}

// An enum that holds itself lives in a store, which the whole program's enums decide together.
func TestAnUpdateRefusesANewEnumThatHoldsItself(t *testing.T) {
	const before = "#line 1 a.elisa\ndef main() -> int:\n    0\n"
	const after = "#line 1 a.elisa\nenum Tree:\n    Leaf(value: i64)\n    Fork(left: Tree, right: Tree)\n\ndef main() -> int:\n    0\n"
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
	if _, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after)); err == nil {
		t.Fatal("the update adds an enum that needs a store")
	}
}
