package interpreter_test

import (
	"testing"

	"elisacore/src/interpreter"
)

// A default reads the top-level declarations it names, whatever the caller calls its own locals.
func TestInterpreterDefaultReadsNamesTheCallerHides(t *testing.T) {
	result := parseAndAnalyzeInterpreterTest(t, "interpreter_default_hidden_name.elisa", `const STEP: i64 = 4
global TOTAL: i64 = 6

const enum Kind of i64:
    High = 5

module Far:
    public:
        const DEEP: i64 = 3

struct Pair:
    x: i64
    y: i64 = STEP

def helper() -> i64:
    7

def twice(value: i64) -> i64:
    value * 2

def constant(less: i64 = STEP) -> i64:
    less

def variable(less: i64 = TOTAL) -> i64:
    less

def member(less: i64 = Kind.High.i64()) -> i64:
    less

def path(less: i64 = Far::DEEP) -> i64:
    less

def call(less: i64 = helper()) -> i64:
    less

def function(change: fn(i64) -> i64 = twice) -> i64:
    change(1)

module Near:
    const STEP: i64 = 8
    public:
        def inside() -> i64:
            constant()

def hiding(STEP: i64, TOTAL: i64, Kind: i64, Far: i64, helper: i64, twice: i64) -> i64:
    pair: Pair = Pair{x: STEP}
    digits: mutable i64 = constant() * 10 + variable()
    digits <- digits * 10 + member()
    digits <- digits * 10 + path()
    digits <- digits * 10 + call()
    digits <- digits * 10 + function()
    digits <- digits * 10 + pair.y
    digits * 10 + Near::inside()

def run() -> i64:
    hiding(0, 0, 0, 0, 0, 0)
`)
	execResult, err := interpreter.Execute(result, interpreter.Options{Entry: "run"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if got := execResult.Return.String(); got != "46537244" {
		t.Fatalf("expected each default to read its declaration, giving 46537244, got %s", got)
	}
}
