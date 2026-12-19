package semantic

import (
	"strings"
	"testing"
)

const shortCircuitShapes = `
enum Shape:
    Circle(radius: i64)
    Square(side: i64)
`

// What an `is` pattern on the left of `and` binds is in scope in the right operand, wherever
// the `and` stands: a comprehension's element, a plain value, a return.
func TestAndRightOperandSeesPatternBindings(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "and_pattern_bindings.elisa", shortCircuitShapes+`
def large(shapes: darray[Shape]&) -> darray[bool]:
    [shape is Shape.Circle(radius) and radius > 2 for shape in shapes]

def first_large(shape: Shape) -> bool:
    flag: bool = shape is Shape.Circle(radius) and radius > 2
    flag
`)
	if all != "" {
		t.Fatalf("the right operand of `and` should see what the left pattern bound, got:\n%s", all)
	}
}

// The right operand of `or` runs where the pattern failed, and nothing after the `and` runs
// only where it matched, so neither sees the binding.
func TestPatternBindingsStayInsideAnd(t *testing.T) {
	for name, body := range map[string]string{
		"or_right_operand": "    shape is Shape.Circle(radius) or radius > 2\n",
		"after_and":        "    flag: bool = shape is Shape.Circle(radius) and radius > 2\n    flag and radius > 0\n",
	} {
		all := analyzeShortCircuitIndexSource(t, name+".elisa", shortCircuitShapes+"\ndef check(shape: Shape) -> bool:\n"+body)
		if !strings.Contains(all, `undefined identifier "radius"`) {
			t.Fatalf("%s: radius must not be in scope, got:\n%s", name, all)
		}
	}
}
