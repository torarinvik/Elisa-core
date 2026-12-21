//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// docs/119 §6: a `|capture|` target must name an existing MUTABLE binding —
// E10 (immutable) / E11 (undefined). A licensed capture that mutates its target is
// otherwise exempt from E4.

func TestCaptureOfImmutableIsE10(t *testing.T) {
	requireOneErrorContaining(t, `
def f(xs: darray[i64]) -> i64:
    total: i64 = 0
    r: i64 =
        for x in xs |acc = 0, total| -> acc:
            acc <- acc + 1
    return total + r
`, `capture "total" is not a `+"`mutable`"+` binding`)
}

func TestCaptureOfUndefinedIsE11(t *testing.T) {
	requireOneErrorContaining(t, `
def f(xs: darray[i64]) -> i64:
    r: i64 =
        for x in xs |acc = 0, missing| -> acc:
            acc <- acc + 1
    return r
`, `capture "missing" names no binding in scope`)
}

func TestCaptureOfMutableRefParamIsLicensed(t *testing.T) {
	// A `mutable T&` reference parameter binds an immutable cell (it can't be rebound, so
	// sym.Mutable is false) but mutating THROUGH it is exactly what a capture licenses. It
	// must be a legal capture target — neither E10 (immutable) nor an E4 hidden-write on
	// the mutating call `p.push(...)` inside the value block.
	errs := semanticErrorsFor(t, `
def sink(p: mutable darray[i64]&) -> i64:
    r: i64 =
        for x in [1, 2, 3] |p, acc = 0| -> acc:
            p.push(x)
            acc <- acc + x
    return r
`)
	for _, e := range errs {
		if strings.Contains(e, "E10") || strings.Contains(e, "value block may not mutate") {
			t.Fatalf("a `mutable T&` ref-param must be a licensed capture target, got: %v", errs)
		}
	}
}

func TestCaptureLicensesOuterMutation(t *testing.T) {
	// A captured mutable may be directly assigned inside the value block (no E4).
	errs := semanticErrorsFor(t, `
def f(xs: darray[i64]) -> i64:
    total: mutable i64 = 0
    r: i64 =
        for x in xs |acc = 0, total| -> acc:
            total <- total + x
            acc <- acc + 1
    return total + r
`)
	for _, e := range errs {
		if strings.Contains(e, "value block may not mutate") {
			t.Fatalf("a captured mutable must be licensed for mutation, got: %v", errs)
		}
	}
}

func TestTrailingAssertEndsVoidValueBlock(t *testing.T) {
	// The last line of a `_ =` block may be an `assert`: it is a statement, and the
	// block has no value.
	errs := semanticErrorsFor(t, `
def twice(x: i64) -> i64:
    return x * 2

def f(counted: mutable darray[i64]&) -> void can[Memory.Allocate, Abort.Panic]:
    _ = |counted|
        counted.push(1)
        applied = twice(3)
        assert(applied == 6)
`)
	if len(errs) != 0 {
		t.Fatalf("trailing assert in a value block must be accepted, got %v", errs)
	}
}

func TestTrailingAssertIsNoBlockValue(t *testing.T) {
	requireOneErrorContaining(t, `
def f(x: i64) -> i64:
    r: i64 =
        y = x + 1
        assert(y > x)
    return r
`, `cannot bind void expression to "r"`)
}
