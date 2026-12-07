package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// The unsafe and progress reports describe a program the compiler accepts, so they reject
// what a build rejects: here, a struct whose field refinement cannot be proven at the
// literal that builds it.
func TestAuditReportsRejectAnUnprovableFieldRefinement(t *testing.T) {
	path := t.TempDir() + "/stale_refinement.elisa"
	source := "struct Positive:\n" +
		"    value: mutable i64 where value > 0\n" +
		"\n" +
		"def corrupt() -> Positive:\n" +
		"    value: mutable i64 = 2\n" +
		"    value <- 0\n" +
		"    return Positive{value: value}\n" +
		"\n" +
		"def main() -> i64:\n" +
		"    return 0\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	for _, mode := range []string{"semantic", "unsafe", "progress"} {
		var stdout, stderr bytes.Buffer
		if code := runCLI([]string{"-emit", mode, path}, &stdout, &stderr); code == 0 {
			t.Fatalf("-emit %s accepted a program a build rejects:\n%s", mode, stdout.String())
		}
		if !strings.Contains(stderr.String(), "could not be proven statically") {
			t.Fatalf("-emit %s rejected the program for another reason:\n%s", mode, stderr.String())
		}
	}
}
