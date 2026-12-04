//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// `[]` where a fixed-size array of known length is expected is that array filled with zeros:
// in a declaration, a loop's header, an assignment, an argument, a return and a struct field.
func TestEmptyLiteralFillsAFixedArrayWithZeros(t *testing.T) {
	analyzeTreeTestSource(t, "zero_filled_array.elisa", `module Probe:
    public:
        const LOADS: u32 = 4

        struct Box:
            items: f32[LOADS]

        def total(items: f32[LOADS]) -> f32:
            items[0] + items[3]

        def fresh() -> f32[3]:
            return []

        def run() -> f32:
            plain: f32[3] = []
            changed: mutable f32[LOADS] = [1.0, 2.0, 3.0, 4.0]
            changed <- []
            boxed: Box = Box{items: []}
            looped: f32[LOADS] =
                for each in 0..<LOADS |values: mutable f32[LOADS] = []| -> values:
                    values[each] <- each.f32()
            plain[0] + changed[1] + total([]) + boxed.items[2] + fresh()[1] + looped[3]
`)
}

// Only `[]` is the zero-filled form: a literal with some elements but fewer than the length
// is still refused.
func TestShortArrayLiteralIsStillRefused(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "short_array_literal.elisa", `def run() -> f32:
    values: f32[4] = [1.0]
    values[0]
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "array literal expects 4 elements, got 1") {
		t.Fatalf("expected the short literal to be refused; got: %s", all)
	}
}

// `[]` fills with zeros, so it is refused where `zeroed` is: here, for elements holding a
// reference, whose zero would be a null one.
func TestEmptyLiteralIsRefusedWhereZeroedIs(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "zero_filled_references.elisa", `struct Holder:
    item: u32&

def run() -> u32:
    holders: Holder[3] = []
    3
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "cannot initialize Holder[3] from `[]`: its zero representation may contain a non-null reference") {
		t.Fatalf("expected `[]` to be refused for elements with a reference; got: %s", all)
	}
}
