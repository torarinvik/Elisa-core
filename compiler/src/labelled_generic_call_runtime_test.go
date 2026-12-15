package main

import (
	"testing"

	"elisacore/src/backend"
)

// expectRunsAtO0AndO2 wants program to build and to return zero from main at both
// levels. Programs here return the number of their first failed check instead.
func expectRunsAtO0AndO2(t *testing.T, program string) {
	t.Helper()
	for _, level := range []backend.OptimizationLevel{backend.OptimizationLevel0, backend.OptimizationLevel2} {
		if output, err := buildRunRefinement(t, program, level); err != nil {
			t.Fatalf("level %v: %v\n%s", level, err, output)
		}
	}
}

// A generic call that leaves its type arguments to inference matches each labelled argument with
// the parameter it names. Inferring from the written order passed a `bool` as an `i64`.
func TestLabelledGenericCallInfersFromNamedParameters(t *testing.T) {
	t.Parallel()
	expectRunsAtO0AndO2(t, `error Problem:
    Odd

struct Holder[T]:
    item: T

def same[T](value: T, less: i64, more: i64 = 7) -> i64 error[Problem]:
    raise Problem.Odd if less == 0
    less * 2 + more

def total[T](value: T, less: i64, more: i64 = 7) -> i64:
    less * 2 + more

def held[T, U](holder: Holder[T], extra: U, less: i64 = 1) -> i64:
    less

def apply[T, R](value: T, change: fn(T) -> R) -> R:
    change(value)

def second[T](first: i64, other: T = 0, last: T = 0) -> i64:
    other.i64() + last.i64() + first

def passed() -> i64 error[Problem]:
    try same(more: 1, less: 20, value: true)

def caught(less: i64) -> i64:
    catch same(less: less, value: true):
        ok: ok
        Problem.Odd: 80

def main() -> i32:
    flag: bool = true
    small: u8 = 200
    four: i64 = 4
    holder: Holder[bool] = Holder[bool]{item: true}
    return 1 if total(less: 20, value: true) != 47
    return 2 if (try same(less: 20, value: true) else 90) != 47
    return 3 if (try passed() else 90) != 41
    return 4 if caught(20) != 47 or caught(0) != 80
    return 5 if (try same[bool](less: 20, value: true) else 90) != 47
    return 6 if flag.total(more: 1, less: 20) != 41
    return 7 if held(less: 5, extra: small, holder: holder) != 5
    return 8 if not apply(change: fn(x: i64) -> bool => x > 3, value: four)
    return 9 if second(last: small, first: 1) != 201
    0
`)
}
