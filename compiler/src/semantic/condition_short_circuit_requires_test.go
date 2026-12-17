//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

func TestConditionShortCircuitRequires(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"or_list", "    return if:\n        start >= total\n        not span_fits(start, total)\n", 0},
		{"and", "    if start < total and span_fits(start, total):\n        return\n", 0},
		{"unsafe_or", "    return if:\n        start < total\n        not span_fits(start, total)\n", 1},
		{"unsafe_and", "    if start >= total and span_fits(start, total):\n        return\n", 1},
		{"no_leak", "    if start < total and span_fits(start, total):\n        pass\n    valid: bool = span_fits(start, total)\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := `def span_fits(start: usize, total: usize) -> bool:
    requires start < total
    ensure result
    return true
def caller(start: usize, total: usize) -> void:
` + tc.body
			result := analyzeContractStrict(t, tc.name+".elisa", source)
			count := 0
			for _, diagnostic := range result.Errors() {
				if strings.Contains(diagnostic, `precondition of "span_fits"`) {
					count++
				} else {
					t.Errorf("unexpected diagnostic: %v", diagnostic)
				}
			}
			if count != tc.failures {
				t.Fatalf("got %d precondition failures, want %d: %v", count, tc.failures, result.Errors())
			}
		})
	}
}

func TestConditionShortCircuitRequiresInvalidatesMutation(t *testing.T) {
	source := `def positive(x: usize) -> bool:
    requires x > 0
    return true
def erase(x: mutable usize&) -> bool:
    x <- 0
    return true
def caller(start: usize) -> void:
    x: mutable usize = start
    if x > 0 and erase(x) and positive(x):
        return
`
	result := analyzeContractStrict(t, "condition_mutation.elisa", source)
	if errors := result.Errors(); len(errors) != 1 || !strings.Contains(errors[0], `precondition of "positive"`) {
		t.Fatalf("the guard fact must not survive erase(x): %v", result.Errors())
	}
}

func TestGuardFallthroughContracts(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
		reject      bool
	}{
		{"both_checked", "not (x > 0.0 and x < 1.0) or bad", false},
		{"double_negative", "not (x > 0.0 and x < 1.0)", false},
		{"partial", "not (x > 0.0) or bad", true},
		{"false_and", "not (x > 0.0 and x < 1.0) and bad", true},
		{"unordered", "x <= 0.0 or x >= 1.0", true},
		{"mutated", "not (x > 0.0 and x < 1.0) or clear(x)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := `error Failure:
    Invalid
def checked(value: f64) -> f64:
    requires value > 0.0 and value < 1.0
    value
def clear(value: mutable f64&) -> bool:
    value <- 0.0
    false
def run(input: f64, bad: bool) -> f64 error[Failure]:
    x: mutable f64 = input
    raise Failure.Invalid if ` + tc.guard + `
    checked(x)
`
			errors := analyzeContractStrict(t, tc.name+".elisa", source).Errors()
			if tc.reject && len(errors) == 1 && strings.Contains(errors[0], `precondition of "checked"`) {
				return
			}
			if tc.reject || len(errors) != 0 {
				t.Fatalf("reject=%v: %v", tc.reject, errors)
			}
		})
	}
}

func TestFallthroughIndependentViewLengths(t *testing.T) {
	source := `error Failure:
    Invalid
def copy(dst: mutable view[i64], src: view[i64]) -> void can[Abort.Panic]:
    requires dst.len == src.len
    for i, v in src.enumerate() |dst|:
        dst[i] <- v
def write(dst: mutable view[i64], level: mutable view[f64]) -> void error[Failure] can[Abort.Panic]:
    raise Failure.Invalid if dst.len != 7 or level.len != 1
    level[0] <- 0.0
    row: i64[7] = []
    copy(dst, row[0:7])
`
	if errors := analyzeContractStrict(t, "lengths.elisa", source).Errors(); len(errors) != 0 {
		t.Fatal(errors)
	}
}
