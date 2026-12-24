package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTreeProgram writes a program of several files into ROOT: one is included inside a
// function, and each has a function whose message names its file.
func writeTreeProgram(t *testing.T, root string, changed map[string]string) {
	t.Helper()
	files := map[string]string{
		"src/main.elisa":        "include \"./parts/words.elisa\"\ninclude \"./parts/sums.elisa\"\n\ndef main() -> int:\n    (Words::length(\"abc\") + Sums::total(4)).int()\n",
		"src/parts/words.elisa": "module Words:\n    public:\n        def length(text: sview) -> i64:\n            requires text.len > 0\n            text.len\n",
		"src/parts/sums.elisa":  "module Sums:\n    public:\n        def total(count: i64) -> i64:\n            values: mutable darray[i64] = [value for value in 0..<count]\n            sum: mutable i64 = 0\n            for value in values |sum|:\n                sum <- sum + value\n            unused: i64 = 3\n            include \"./last.elisa\"\n\n        def scanned(length: usize) -> usize:\n            place: mutable usize = 0\n            machine over place % 2 while place < length:\n                state Even\n                state Odd\n                start Even\n                Even, _:\n                    place <- place + 1\n                    -> Odd\n                Odd, _:\n                    place <- place + 3\n                    -> Even\n            place\n",
		"src/parts/last.elisa":  "return sum + 1\n",
	}
	for name, text := range changed {
		files[name] = text
	}
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A new checkout starts from the analysis of another one, and what it builds and reports is
// what an analysis from nothing gives there, also when a file differs or is new, and when one
// checkout lies inside the other.
func TestANewTreeStartsFromTheAnalysisOfAnother(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]string{"ELISAC_BUILD_CACHE_DIR": filepath.Join(dir, "cache"), "ELISACORE_ANALYSIS_CACHE": "1", "ELISACORE_ANALYSIS_BOOTSTRAP": "0", "ELISACORE_ANALYSIS_CACHE_DEBUG": "1", "ELISACORE_BUILD_CACHE": "0", "ELISACORE_RETAINED_SERVER": ""}
	fresh := map[string]string{"ELISACORE_ANALYSIS_CACHE": "0", "ELISACORE_ANALYSIS_CACHE_DEBUG": "0", "ELISACORE_BUILD_CACHE": "0", "ELISACORE_RETAINED_SERVER": ""}
	build := func(env map[string]string, root, name string) (string, int, []byte) {
		object := filepath.Join(dir, name)
		_ = os.Remove(object)
		text, code := runDiskCLIChildResult(t, env, "-emit", "obj", "-O0", "-o", object, filepath.Join(root, "src/main.elisa"))
		data, _ := os.ReadFile(object)
		return text, code, data
	}
	first := filepath.Join(dir, "first")
	writeTreeProgram(t, first, nil)
	if text, code, _ := build(stored, first, "first.o"); code != 0 || !strings.Contains(text, "store bytes=") {
		t.Fatalf("the first tree is not stored: %d\n%s", code, text)
	}
	const reuse = "replay the baseline of "
	for _, tree := range []struct {
		folder  string
		changed map[string]string
		reused  bool
	}{
		{"another-checkout", nil, true},
		{"s", map[string]string{"src/parts/words.elisa": "module Words:\n    public:\n        # The length in bytes.\n        def length(text: sview) -> i64:\n            requires text.len > 1\n            text.len * 2\n"}, true},
		{"first/.worktrees/inner", map[string]string{"src/parts/last.elisa": "\nreturn sum + 2\n"}, true},
		{"wrong", map[string]string{"src/parts/last.elisa": "return missing + 2\n"}, true},
		{"named", map[string]string{"src/main.elisa": "include \"./parts/words.elisa\"\ninclude \"./parts/sums.elisa\"\ninclude \"./parts/more.elisa\"\n\ndef main() -> int:\n    (More::twice(2) + Sums::total(4)).int()\n", "src/parts/more.elisa": "module More:\n    public:\n        def twice(value: i64) -> i64:\n            value + value\n"}, false},
	} {
		root := filepath.Join(dir, tree.folder)
		writeTreeProgram(t, root, tree.changed)
		want, wantCode, wantObject := build(fresh, root, "fresh.o")
		got, gotCode, gotObject := build(stored, root, "stored.o")
		if tree.reused && !strings.Contains(got, reuse) {
			t.Errorf("%s starts from nothing:\n%s", tree.folder, got)
		}
		if tree.reused && wantCode == 0 && strings.Contains(got, "fallback:") {
			t.Errorf("%s gives up what it started from:\n%s", tree.folder, got)
		}
		if gotCode != wantCode || diskDiagnosticTranscript(got) != diskDiagnosticTranscript(want) {
			t.Errorf("%s: %d\n%s\nfrom nothing: %d\n%s", tree.folder, gotCode, got, wantCode, want)
		}
		if !bytes.Equal(gotObject, wantObject) {
			t.Errorf("%s: another object than from nothing (%d and %d bytes)", tree.folder, len(gotObject), len(wantObject))
		}
		if again, code, _ := build(stored, root, "again.o"); wantCode == 0 && (code != 0 || !strings.Contains(again, "reuse unchanged revision")) {
			t.Errorf("%s has no analysis of its own afterwards: %d\n%s", tree.folder, code, again)
		}
	}
}

func TestReplaceFolderStopsAtTheEndOfAName(t *testing.T) {
	for text, want := range map[string]string{
		"/trees/a":            "/new",
		"/trees/a/src":        "/new/src",
		"/trees/ab/src":       "/trees/ab/src",
		"X=/trees/a:/trees/a": "X=/new:/new",
		"[\"/trees/a\"]":      "[\"/new\"]",
		"/other":              "/other",
	} {
		if got := replaceFolder(text, "/trees/a", "/new"); got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
}
