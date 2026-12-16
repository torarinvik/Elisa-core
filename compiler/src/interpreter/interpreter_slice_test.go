package interpreter_test

import (
	"elisacore/src/interpreter"
	"testing"
)

func TestExecuteOmittedSliceBounds(t *testing.T) {
	result := parseAndAnalyzeInterpreterTest(t, "slice.elisa", `def run() -> bool:
    values: i64[3] = [3, 7, 9]
    part = values[:][1:][:1]
    return part.len == 1 and part[0] == 7
`)
	executed, err := interpreter.Execute(result, interpreter.Options{Entry: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if got := executed.Return.String(); got != "true" {
		t.Fatalf("unexpected slice result %s", got)
	}
}
