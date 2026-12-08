package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A test run builds its generated runner under a name of its own (testRunnerProgram), so
// after an edit the runner's analysis replays the state the previous run stored, as the
// tested program's own analysis does, and the run reports what a run without caches does.
func TestTestRunnerReplaysItsAnalysisAfterAnEdit(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "program.elisa")
	cached := map[string]string{
		"ELISAC_BUILD_CACHE_DIR":         filepath.Join(dir, "cache"),
		"ELISACORE_ANALYSIS_CACHE":       "1",
		"ELISACORE_ANALYSIS_CACHE_DEBUG": "1",
		"ELISACORE_RETAINED_SERVER":      "",
		"ELISACORE_TEST_CACHE":           "0",
	}
	uncached := map[string]string{
		"ELISACORE_ANALYSIS_CACHE":  "0",
		"ELISACORE_BUILD_CACHE":     "0",
		"ELISACORE_RETAINED_SERVER": "",
		"ELISACORE_TEST_CACHE":      "0",
	}
	base := "def helper(x: i64) -> i64:\n    return x + 1\n\n@test\ndef helper_adds_one() -> void:\n    assert helper(6) == 7\n"
	for step, text := range []string{base, strings.Replace(base, "x + 1", "1 + x", 1), strings.Replace(base, "x + 1", "x + 2", 1)} {
		if err := os.WriteFile(source, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		got, code := runDiskCLIChildResult(t, cached, "-emit", "test", source)
		want, wantCode := runDiskCLIChildResult(t, uncached, "-emit", "test", source)
		if code != wantCode || testSummaryLine(got) != testSummaryLine(want) || testSummaryLine(got) == "" {
			t.Fatalf("step %d: cached run %d %q, uncached run %d %q\n%s", step, code, testSummaryLine(got), wantCode, testSummaryLine(want), got)
		}
		states, _ := filepath.Glob(filepath.Join(dir, "cache", "analysis", "*.state"))
		if len(states) != 2 {
			t.Fatalf("step %d: want the program's and the runner's analysis states, found %v", step, states)
		}
		if step > 0 && strings.Count(got, "replay baseline") != 2 {
			t.Fatalf("step %d: the program and its runner should both replay their states:\n%s", step, got)
		}
	}
}

// testSummaryLine is the `[ SUMMARY  ]` line of a test run's output, or "".
func testSummaryLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "[ SUMMARY  ]") {
			return line
		}
	}
	return ""
}
