package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"elisacore/src/semantic"
)

func TestTestCallNameQualifiesModulePath(t *testing.T) {
	cases := map[string]*semantic.AnnotatedFunc{
		"plain":                {Name: "plain"},
		"Solo::inner":          {Name: "inner", Namespace: "Solo"},
		"Outer::Inner::nested": {Name: "nested", Namespace: "Outer.Inner"},
	}
	for want, fn := range cases {
		if got := testCallName(fn); got != want {
			t.Errorf("testCallName(%+v) = %q, want %q", fn, got, want)
		}
	}
}

// A `@test` inside a module is called through its module path; the report
// still shows the bare name, as for any other test.
func TestRunCLITestRunnerCallsModuleTestsQualified(t *testing.T) {
	path := filepath.Join(t.TempDir(), "module_tests.elisa")
	source := "module Outer:\n    module Inner:\n        @test\n        def nested() -> void:\n            return\n\n@test\ndef top() -> void:\n    return\n"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test-runner", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	runner := stdout.String()
	for _, want := range []string{"Outer::Inner::nested()", "top()", "[ RUN      ] nested"} {
		if !strings.Contains(runner, want) {
			t.Errorf("runner lacks %q:\n%s", want, runner)
		}
	}
}
