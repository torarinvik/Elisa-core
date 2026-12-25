package semantic

import (
	"strings"
	"testing"
	"time"

	"elisacore/src/lexer"
	"elisacore/src/parser"
)

func structCycleErrors(t *testing.T, src string) string {
	t.Helper()
	p := parser.New(lexer.New("struct_cycle.elisa", []byte(src)).Tokenize())
	file := p.ParseFile("struct_cycle.elisa")
	if errs := p.Errors(); len(errs) != 0 {
		t.Fatalf("parse errors: %v", errs)
	}
	return strings.Join(Analyze(file).Errors(), "\n")
}

// A struct that contains itself by value has no finite layout. It used to pass analysis and
// then crash the LLVM backend with a Go stack overflow (lowerType <-> ensureStructBody).
func TestStructContainingItselfByValueIsRejected(t *testing.T) {
	direct := structCycleErrors(t, "struct A:\n    a: A\n\ndef main() -> i32:\n    return 0\n")
	if !strings.Contains(direct, `struct "A" cannot contain "A" by value`) {
		t.Fatalf("direct self-containment not rejected:\n%s", direct)
	}
	mutual := structCycleErrors(t, "struct A:\n    b: B\nstruct B:\n    a: A\n\ndef main() -> i32:\n    return 0\n")
	if !strings.Contains(mutual, `struct "A" cannot contain "A" by value`) || !strings.Contains(mutual, `struct "B" cannot contain "B" by value`) {
		t.Fatalf("mutual self-containment not rejected:\n%s", mutual)
	}
}

// Indirection breaks the cycle: references and containers stay legal, and so does a
// non-cyclic by-value nesting.
func TestStructSelfReferenceThroughIndirectionIsAccepted(t *testing.T) {
	for _, src := range []string{
		"struct Node:\n    next: Node&?\n    v: i32\n\ndef main() -> i32:\n    return 0\n",
		"struct Tree:\n    kids: darray[Tree]\n\ndef main() -> i32:\n    return 0\n",
		"struct P:\n    x: i32\nstruct Q:\n    p: P\n    p2: P\n\ndef main() -> i32:\n    return 0\n",
	} {
		if got := structCycleErrors(t, src); strings.Contains(got, "by value") {
			t.Fatalf("indirect/acyclic struct wrongly rejected:\n%s\n%s", src, got)
		}
	}
}

// structCycleErrorsWithin fails instead of hanging the suite when analysis does not finish.
func structCycleErrorsWithin(t *testing.T, src string) string {
	t.Helper()
	done := make(chan string, 1)
	go func() { done <- structCycleErrors(t, src) }()
	select {
	case got := <-done:
		return got
	case <-time.After(20 * time.Second):
		t.Fatalf("analysis did not terminate:\n%s", src)
		return ""
	}
}

// Two by-value self fields used to hang analysis after the diagnostic: field-recursive walks
// such as callback-carrying type specialization are bounded by depth only, so they visited
// 2^256 nodes (one input ran for 43 hours). The fields that close the cycle are now cut.
func TestStructWithTwoSelfFieldsByValueTerminates(t *testing.T) {
	for _, src := range []string{
		"struct Node:\n    left: Node\n    right: Node\n\ndef copy(value: Node) -> Node:\n    result: Node = value\n    result\n",
		"struct A:\n    b1: B\n    b2: B\nstruct B:\n    a1: A\n    a2: A\n\ndef copy(value: A) -> A:\n    result: A = value\n    result\n",
	} {
		got := structCycleErrorsWithin(t, src)
		if !strings.Contains(got, "cannot contain") || strings.Contains(got, "recursion limit") {
			t.Fatalf("want only the by-value cycle diagnostic:\n%s\n%s", src, got)
		}
	}
}

// A generic struct naming an instance of itself by value has no finite layout for any type
// argument. It used to pass the check and overflow the Go stack or hang in later walks.
func TestGenericStructContainingItselfByValueIsRejected(t *testing.T) {
	for _, src := range []string{
		"struct Node[T]:\n    value: T\n    left: Node[T]\n\ndef copy(value: Node[i64]) -> Node[i64]:\n    result: Node[i64] = value\n    result\n",
		"struct Box[T]:\n    value: T\nstruct Node[T]:\n    left: Node[Box[T]]\n    right: Node[Box[T]]\n\ndef copy(value: Node[i64]) -> Node[i64]:\n    result: Node[i64] = value\n    result\n",
	} {
		if got := structCycleErrorsWithin(t, src); !strings.Contains(got, `struct "Node" cannot contain "Node" by value`) {
			t.Fatalf("generic self-containment not rejected:\n%s\n%s", src, got)
		}
	}
}

// Nesting a generic struct through its type parameter is finite and stays legal.
func TestGenericStructNestedThroughTypeParameterIsAccepted(t *testing.T) {
	src := "struct Wrap[T]:\n    value: T\nstruct Pair[T]:\n    first: Wrap[T]\n    second: Wrap[T]\nstruct List[T]:\n    value: T\n    next: List[T]&?\n\n" +
		"def nested(value: Wrap[Wrap[i64]]) -> Wrap[Wrap[i64]]:\n    result: Wrap[Wrap[i64]] = value\n    result\n\n" +
		"def main() -> i32:\n    inner: Wrap[i64] = Wrap[i64]{value: 3}\n    outer: Wrap[Wrap[i64]] = nested(Wrap[Wrap[i64]]{value: inner})\n    pair: Pair[i64] = Pair[i64]{first: inner, second: outer.value}\n    return 0\n"
	if got := structCycleErrorsWithin(t, src); got != "" {
		t.Fatalf("finite generic nesting wrongly rejected:\n%s", got)
	}
}

func TestValueCycleThroughFixedArrayIsRejected(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "array_value_cycle.elisa", `
struct Order:
    first_line: Line

struct Line:
    orders: Order[2]

def main() -> i32:
    return 0
`)
	errors := strings.Join(result.Errors(), "\n")
	for _, want := range []string{`struct "Order" cannot contain "Order" by value`, `struct "Line" cannot contain "Line" by value`} {
		if !strings.Contains(errors, want) {
			t.Fatalf("expected %q, got:\n%s", want, errors)
		}
	}
}

func TestGrowableArrayOfOwnStructRemainsValid(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "darray_of_own_struct.elisa", `
struct Tree:
    children: darray[Tree]

def main() -> i32:
    return 0
`)
	if errors := strings.Join(result.Errors(), "\n"); strings.Contains(errors, "by value") {
		t.Fatalf("a growable array stores its elements elsewhere:\n%s", errors)
	}
}

func TestFixedArrayOfLinearValuesMustBeConsumed(t *testing.T) {
	const declarations = `
linear struct Token:
    value: u32

def hand_over(items: Token[2]) -> void:
    _ = move items
`
	leaked := analyzeTreeTestSourceWithSemanticErrors(t, "linear_array_leak.elisa", declarations+`
def make() -> u32:
    items: Token[2] = [Token{value: 1}, Token{value: 2}]
    3
`)
	if errors := strings.Join(leaked.Errors(), "\n"); !strings.Contains(errors, `linear value "items" must be consumed before scope exit`) {
		t.Fatalf("a dropped fixed array of linear values leaks them, got:\n%s", errors)
	}
	moved := analyzeTreeTestSourceWithSemanticErrors(t, "linear_array_moved.elisa", declarations+`
def make() -> u32:
    items: Token[2] = [Token{value: 1}, Token{value: 2}]
    hand_over(move items)
    3
`)
	if errors := strings.Join(moved.Errors(), "\n"); strings.Contains(errors, "must be consumed") {
		t.Fatalf("moving the array to a callee consumes it:\n%s", errors)
	}
}

// An optional, a tuple and a generic struct store their values inline as well.
func TestValueCycleThroughInlineStorageIsRejected(t *testing.T) {
	for name, src := range map[string]string{
		"optional":                     "struct Loop:\n    value: i64\n    next: Loop?\n",
		"tuple":                        "struct Loop:\n    value: i64\n    next: (item: Loop, count: i64)\n",
		"optional array":               "struct Loop:\n    value: i64\n    next: Loop[2]?\n",
		"optional through another":     "struct Loop:\n    next: Other\nstruct Other:\n    back: Loop?\n",
		"generic optional":             "struct Loop[T]:\n    value: T\n    next: Loop[T]?\n",
		"generic through another":      "struct Loop[T]:\n    value: T\n    next: Other[T]\nstruct Other[T]:\n    back: Loop[T]?\n",
		"argument stored inline":       "struct Box[T]:\n    value: T\nstruct Loop:\n    next: Box[Loop]\n",
		"argument passed on and held":  "struct Outer[T]:\n    inner: Box[T]\nstruct Box[T]:\n    value: T?\nstruct Loop:\n    next: Outer[Loop]\n",
		"second argument stored":       "struct Pair[A, B]:\n    first: A&\n    second: B\nstruct Loop:\n    next: Pair[i64, Loop]\n",
		"generic argument of its kind": "struct Box[T]:\n    value: T\nstruct Loop[T]:\n    next: Box[Loop[T]]\n",
	} {
		t.Run(name, func(t *testing.T) {
			got := structCycleErrorsWithin(t, src+"\ndef main() -> i64:\n    42\n")
			if !strings.Contains(got, `struct "Loop" cannot contain "Loop" by value; use a reference type instead`) || strings.Contains(got, "recursion limit") {
				t.Fatalf("want only the refusal of the field:\n%s", got)
			}
		})
	}
}

// Storage elsewhere ends the cycle, also behind a type parameter that is not stored inline.
func TestStructHoldingItselfElsewhereIsAccepted(t *testing.T) {
	for name, src := range map[string]string{
		"generic reference":          "struct Loop[T]:\n    value: T\n    next: Loop[T]&?\n",
		"generic list":               "struct Loop[T]:\n    value: T\n    next: darray[Loop[T]]\n",
		"list through another":       "struct Loop[T]:\n    value: T\n    next: Other[T]\nstruct Other[T]:\n    back: darray[Loop[T]]\n",
		"argument behind reference":  "struct Box[T]:\n    value: T&\nstruct Loop[T]:\n    value: T\n    next: Box[Loop[T]]?\n",
		"argument that names a kind": "struct Id[T]:\n    value: i64\nstruct Loop[T]:\n    value: T\n    id: Id[Loop[T]]\n",
		"first argument only":        "struct Pair[A, B]:\n    first: A&\n    second: B\nstruct Loop[T]:\n    value: T\n    next: Pair[Loop[T], i64]\n",
	} {
		t.Run(name, func(t *testing.T) {
			got := structCycleErrorsWithin(t, src+"\ndef value_of(loop: Loop[i64]&) -> i64:\n    loop.value\n\ndef main() -> i64:\n    42\n")
			if got != "" {
				t.Fatalf("wrongly refused:\n%s", got)
			}
		})
	}
}
