package semantic

import (
	"strings"
	"testing"
)

func TestTupleCallReassignmentOverlappingArguments(t *testing.T) {
	analyzeTreeTestSource(t, "tuple_call.elisa", `def step(current: i64) -> (a: i64, b: i64):
    (current + 1, current + 2)

def swap(a: i64, b: i64) -> (first: i64, second: i64):
    (b, a)

def use() -> i64:
    first: mutable i64 = 0
    second: mutable i64 = 2
    first, second <- step(second)
    first, second <- swap(first, second)
    first, second <- first.swap(second)
    first + second
`)
}

func TestTupleCallMixedThreadsAndValues(t *testing.T) {
	analyzeTreeTestSource(t, "mixed_call.elisa", `struct Cursor:
    index: mutable i64

def step(cursor: lmut Cursor, current: i64) -> (a: i64, b: i64):
    cursor.index <- cursor.index + 1
    (current + 1, current + 2)

def use() -> i64:
    cursor: mutable Cursor = Cursor{index: 0}
    first: mutable i64 = 0
    second: mutable i64 = 2
    first, cursor, second <- cursor.step(second)
    first + second + cursor.index
`)
}

func TestTupleCallCannotEraseOrdinaryArguments(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "missing_return.elisa", `def step(current: i64) -> i64:
    current + 1

def use() -> i64:
    first: mutable i64 = 0
    second: mutable i64 = 2
    first, second <- step(second)
    first + second
`)
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "tuple destructuring requires a tuple value") {
		t.Fatalf("expected a missing tuple diagnostic, got %s", errors)
	}
}

func TestTupleCallBuiltinThread(t *testing.T) {
	analyzeTreeTestSource(t, "builtin_thread.elisa", `def use() -> i64 can[Memory.Allocate, Abort.Panic]:
    numbers: mutable darray[i64] = [3, 4]
    number: mutable i64 = 0
    numbers, number <- numbers.pop()
    number + numbers.len.i64()
`)
}
