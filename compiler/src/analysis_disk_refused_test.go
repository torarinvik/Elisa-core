package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const refusedAnalysisSource = `struct Holder:
    xs: mutable darray[i64] = []
    own: mutable darray[i64] = []

def stash(h: mutable Holder&, xs: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        fresh: mutable darray[i64] = []
        fresh.push(7)
        h.own <- fresh
        h.xs.extend(xs)

def fill(h: mutable Holder&) -> void:
    can Memory.Allocate, Abort.Panic:
        local: mutable darray[i64] = []
        local.push(1)
        stash(h, local)

def first(value: i64) -> i64:
    value + 1

def second(value: i64) -> i64:
    value + 2

def main() -> i64:
    first(1) + second(2)
`

// refusedAnalysisStep is one version of a program and what each compilation has to say of it.
type refusedAnalysisStep struct {
	name    string
	edits   [][2]string
	refuses []string
	accepts []string
}

func storedAnalysisEnvironment(dir string) map[string]string {
	return map[string]string{
		"ELISAC_BUILD_CACHE_DIR":         filepath.Join(dir, "cache"),
		"ELISACORE_ANALYSIS_CACHE":       "1",
		"ELISACORE_RETAINED_SERVER":      "",
		"ELISACORE_ANALYSIS_CACHE_DEBUG": "1",
	}
}

// Every compilation says what one without a stored analysis says, whatever the versions before
// it were: a refusal stays until its cause is gone, and comes back with it.
func TestStoredAnalysisNeverLosesARefusal(t *testing.T) {
	firstWrong := [2]string{"value + 1", "value + missing_one"}
	secondWrong := [2]string{"value + 2", "value + missing_two"}
	keeps := [2]string{"h.xs.extend(xs)", "h.xs <- xs"}
	const kept = "call may store a value in region"
	both := refusedAnalysisStep{"both", [][2]string{firstWrong, secondWrong}, []string{"missing_one", "missing_two"}, []string{kept}}
	one := refusedAnalysisStep{"one", [][2]string{secondWrong}, []string{"missing_two"}, []string{"missing_one", kept}}
	clean := refusedAnalysisStep{"clean", nil, nil, []string{"missing_one", "missing_two", kept}}
	callee := refusedAnalysisStep{"callee", [][2]string{keeps}, []string{kept}, []string{"missing_one", "missing_two"}}
	calleeAndOne := refusedAnalysisStep{"callee and one", [][2]string{keeps, firstWrong}, []string{kept, "missing_one"}, []string{"missing_two"}}
	for name, steps := range map[string][]refusedAnalysisStep{
		"one of two corrected":        {both, one, one, clean, clean},
		"a new one beside an old one": {one, both, both, one},
		"from an accepted program":    {clean, one, both, clean, callee, clean},
		"a changed callee":            {clean, callee, callee, calleeAndOne, callee, clean},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "program.elisa")
			environment := storedAnalysisEnvironment(dir)
			for i, step := range steps {
				text := refusedAnalysisSource
				for _, edit := range step.edits {
					text = strings.Replace(text, edit[0], edit[1], 1)
				}
				if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				said, code := runDiskCLIChildResult(t, environment, "-emit", "semantic", source)
				if (code != 0) != (len(step.refuses) != 0) {
					t.Fatalf("step %d, %s: exit %d\n%s", i, step.name, code, said)
				}
				for _, refusal := range step.refuses {
					if !strings.Contains(said, refusal) {
						t.Fatalf("step %d, %s lost %q\n%s", i, step.name, refusal, said)
					}
				}
				for _, refusal := range step.accepts {
					if strings.Contains(said, refusal) {
						t.Fatalf("step %d, %s still says %q\n%s", i, step.name, refusal, said)
					}
				}
			}
		})
	}
}

// A refused edit leaves the accepted analysis in the store, so the correction starts from it.
func TestRefusedEditKeepsTheAcceptedBaseline(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "program.elisa")
	environment := storedAnalysisEnvironment(dir)
	said := ""
	for _, replacement := range []string{"value + 1", "value + missing_one", "value + 3"} {
		text := strings.Replace(refusedAnalysisSource, "value + 1", replacement, 1)
		if err := os.WriteFile(source, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		said, _ = runDiskCLIChildResult(t, environment, "-emit", "semantic", source)
	}
	if !strings.Contains(said, "update changed=1") {
		t.Fatalf("the correction did not start from the accepted analysis:\n%s", said)
	}
}
