package semantic

import (
	"strings"
	"testing"
)

// A guard on a catch arm is a bool read with the arm's binder in scope, and the
// arm falls through to the next one when the guard is false.
func TestAnalyzeCatchArmGuardReadsBinder(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "catch_guard_binder.elisa", `
error E:
	Bad1
	Bad2(value: u32)

extern f() -> i64 error[E]

def g(limit: u32) -> i64:
	return catch f():
		n: n
		E.Bad2(x) if x > limit: 1
		error e if e == E.Bad1: 2
		error other: 3
`)
}

// A guard that is not bool is an error.
func TestAnalyzeCatchArmGuardMustBeBool(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "catch_guard_type.elisa", `
error E:
	Bad

extern f() -> i64 error[E]

def g(limit: i64) -> i64:
	return catch f():
		n: n
		error e if limit: 1
		error other: 2
`)
	if got := strings.Join(result.Errors(), "\n"); !strings.Contains(got, "guard must be bool") {
		t.Fatalf("expected a bool guard error; got: %s", got)
	}
}

// Guarded arms never count toward a catch's totality: a catch whose only arm for
// an error is guarded is non-exhaustive.
func TestAnalyzeGuardedCatchArmsDoNotCoverErrors(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "catch_guard_total.elisa", `
error E:
	Bad1
	Bad2

extern f() -> i64 error[E]

def g(limit: i64) -> i64:
	return catch f():
		n: n
		E.Bad1: 1
		error e if limit > 0: 2
`)
	if got := strings.Join(result.Errors(), "\n"); !strings.Contains(got, "non-exhaustive catch over E; missing E.Bad2") {
		t.Fatalf("expected a non-exhaustive catch error; got: %s", got)
	}
}

// An unguarded arm after a guarded arm for the same tag is reachable.
func TestAnalyzeGuardedCatchArmLeavesLaterArmReachable(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "catch_guard_reachable.elisa", `
error E:
	Bad1
	Bad2

extern f() -> i64 error[E]

def g(limit: i64) -> i64:
	return catch f():
		n: n
		E.Bad1 if limit > 0: 1
		E.Bad1: 2
		error e if limit < 0: 3
		error other: 4
`)
}

// An arm that already failed with its own error does not also report the arms as
// incompatible: the invalid arm type is a consequence, not a second mistake.
func TestAnalyzeCatchArmInvalidTypeHasNoFollowOn(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "catch_arm_invalid.elisa", `
error Problem:
	First

extern fallible(flag: i32) -> i64 error[Problem]

def run(flag: i32) -> i64:
	catch fallible(flag):
		value:
			value
		Problem.First:
			return 0 if flag > 5
`)
	got := strings.Join(result.Errors(), "\n")
	if !strings.Contains(got, "match expression arm must end with an expression") {
		t.Fatalf("expected the arm error; got: %s", got)
	}
	if strings.Contains(got, "arms are incompatible") {
		t.Fatalf("unexpected follow-on incompatibility error; got: %s", got)
	}
}

func TestNestedCatchTailInConditional(t *testing.T) {
	const source = `
error Failure:
    Missing

extern read(key: i64) -> i64 error[Failure]

def total(key: i64) -> i64:
    catch read(key):
        first:
            if first < 0:
                0
            else:
                catch read(first):
                    second:
                        first + second
                    error failure:
                        first
        error failure:
            0
`
	analyzeFunctionAnalysisTestSource(t, "nested_catch.elisa", source)
	incomplete := strings.Replace(source, "first + second", "return second if second > 0", 1)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "fallthrough.elisa", incomplete)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "must end with an expression") {
		t.Fatal(result.Errors())
	}
}

func TestCatchConditionalValues(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "catch_value.elisa", `
error Failure:
    Missing

extern read(key: i64) -> i64 error[Failure]

def result(key: i64) -> bool:
    return catch read(key):
        value:
            if key > 0:
                value == key
            else:
                false
        error failure:
            if key == 0:
                failure == Failure.Missing
            else:
                false
`)
}
