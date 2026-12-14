package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// range_query_smoke runs `any`, `all` and `count` over empty, one-element and many-element ranges in
// every direction, including a query nested in another query's condition.
func TestRunCLIRangeQuerySmoke(t *testing.T) {
	t.Parallel()
	repoRoot := repoRootFromMainTest(t)
	fixturePath := filepath.Join(repoRoot, "compiler", "range_query_smoke.elisa")

	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"-emit", "test", fixturePath}, &stdout, &stderr); code != 0 {
		t.Fatalf("range query smoke failed (%d):\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "[       OK ] range_query_smoke") {
		t.Fatalf("expected range_query_smoke to pass, got:\n%s", stdout.String())
	}
}
