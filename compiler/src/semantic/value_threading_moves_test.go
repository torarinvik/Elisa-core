package semantic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A local passed to a function that takes it by value and hands it back is moved into the
// call; using it afterwards is rejected unless the statement wrote the result back to it.
// Each .neg fixture names its expected message in EXPECT; each .pos fixture is accepted.
func TestValueThreadingUseAfterMoveRejected(t *testing.T) {
	dir := filepath.Join("testdata", "value_threading")
	expect, err := os.ReadFile(filepath.Join(dir, "EXPECT"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(expect)), "\n") {
		name, want, _ := strings.Cut(line, "\t")
		source, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		result := analyzeTreeTestSourceWithSemanticErrors(t, name, string(source))
		if got := strings.Join(result.Errors(), "\n"); !strings.Contains(got, want) {
			t.Errorf("%s: want %q, got:\n%s", name, want, got)
		}
	}
}

func TestValueThreadingRefilledLocalsAccepted(t *testing.T) {
	names, err := filepath.Glob(filepath.Join("testdata", "value_threading", "*.pos.elisa"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no .pos fixtures: %v", err)
	}
	for _, path := range names {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		result := analyzeTreeTestSourceWithSemanticErrors(t, name, string(source))
		for _, e := range result.Errors() {
			t.Errorf("%s rejected: %s", name, e)
		}
	}
}
