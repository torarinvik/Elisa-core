package interpreter_test

import (
	"elisacore/src/interpreter"
	"testing"
)

func TestErrorOrdinalCast(t *testing.T) {
	result := parseAndAnalyzeInterpreterTest(t, "ordinal.elisa", `error Reason:
    First
    Second

def run() -> i64:
    Reason.Second.i64()
`)
	execution, err := interpreter.Execute(result, interpreter.Options{Entry: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if got := execution.Return.String(); got != "1" {
		t.Fatalf("second tag ordinal = %s, want 1", got)
	}
}
