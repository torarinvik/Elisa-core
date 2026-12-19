package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"elisacore/src/backend"
)

// resumableRefusals gives the words that each refused fixture must be refused with.
var resumableRefusals = map[string]string{
	"borrowed_argument":        `"held" in this resumable installation is or holds a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; pass values only`,
	"borrowed_capture":         `resumable handler "Into" captures a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; capture values only`,
	"borrowed_field":           `"held" in this resumable installation is or holds a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; pass values only`,
	"borrowed_item":            `"receive" in this resumable installation is or holds a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; pass values only`,
	"borrowed_module_answer":   `resumable handler "Park" captures a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; capture values only`,
	"deferred_operation":       `deferred code cannot perform an operation of a resumable handler, because a cancelled computation runs it too`,
	"dropped":                  `linear value "rest" must be consumed before scope exit`,
	"dropped_in_tuple":         `linear value "held._0" must be consumed before scope exit`,
	"dropped_in_optional":      `linear value "held" must be consumed before scope exit`,
	"effect_role_source":       `unknown function annotation @elisa_effect on "pretend"`,
	"fallible_operation":       `operation "ask" of resumable handler "Grow" replies with a value or an error; reply with a plain value, or an enum that names the failure`,
	"fallible_resume":          "resumable handler \"Doubling\" is installed around a helper that can fail, so its clauses may continue the computation only by `return Effects::resume(...)` or `return Effects::proceed(...)` in tail position, where the installation raises the failure; cancel, or answer, otherwise",
	"install_shape":            "resumable handler \"Twice\" must be installed around a single `return helper(arguments)` statement, outside any other handler installation",
	"nested_growth":            `a clause of this resumable installation, "Gather__told", grows storage that its capture "items" borrows, but a clause that goes on after its resume is continued where the region of that storage is unknown; resume in tail position or cancel in every clause`,
	"owned_capture":            `resumable handler "Offset" captures a value that owns storage, such as an array, and its continuation can outlive the installation and that storage through its answer, a capture or a global; pass the value to the helper or send it with an operation, which copy it`,
	"null_for_value":           `variable "clause answer" expects i64, got null`,
	"other_type":               `struct literal "Item" has no field "size"`,
	"resume_twice":             `linear value "rest" cannot be used: usage facts were consumed by argument to call "Effects.resume"`,
	"resume_twice_in_tuple":    `linear value "held._0" cannot be used: usage facts were consumed by argument to call "Effects.resume"`,
	"resume_twice_in_optional": `"held" cannot be used: usage facts were consumed by bind to "found"`,
	"single_use_capture":       `resumable handler "Hold" captures a value that can be used only once, and each of its operations takes the captures again; capture a value that can be copied`,
	"uncopied_reply":           `a dict, a set or an enum owning storage cannot be sent to or kept from a suspended computation; send an array or a struct of arrays`,
}

// TestResumableEffects compiles every program in the fixture folder. A `.neg.elisa` one
// must be refused in the words above; any other must return zero, optimized or not.
func TestResumableEffects(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	paths, err := filepath.Glob(filepath.Join(repoRootFromMainTest(t), "compiler", "test", "fixtures", "resumable_effects", "*.elisa"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures found: %v", err)
	}
	refused := 0
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".elisa")
		if program, negative := strings.CutSuffix(name, ".neg"); negative {
			refused++
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				want, known := resumableRefusals[program]
				if !known {
					t.Fatalf("no expected refusal for %s", name)
				}
				if diagnostics, accepted := analyzeResumableFixture(t, path, nil); accepted || !strings.Contains(diagnostics, want) {
					t.Fatalf("accepted=%v, want a refusal containing %q, got:\n%s", accepted, want, diagnostics)
				}
			})
			continue
		}
		for level, optimization := range map[string]backend.OptimizationLevel{"O0": backend.OptimizationLevel0, "O2": backend.OptimizationLevel2} {
			t.Run(name+"/"+level, func(t *testing.T) {
				t.Parallel()
				if diagnostics, accepted := analyzeResumableFixture(t, path, &optimization); !accepted {
					t.Fatalf("refused:\n%s", diagnostics)
				}
			})
		}
	}
	if refused != len(resumableRefusals) {
		t.Fatalf("%d refused fixtures for %d expected refusals", refused, len(resumableRefusals))
	}
}

// Bounds checks keep more of the answer in memory, where the optimizer relies on the size
// of each copy of it.
func TestLargeResumableAnswersWithBoundsChecks(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	t.Setenv("ELISACORE_FORCE_BOUNDS_CHECK", "1")
	optimization := backend.OptimizationLevel2
	for _, name := range []string{"fallible_production", "kept_in_captures", "large_fallible_answer", "large_replies", "resumed_elsewhere"} {
		path := filepath.Join(repoRootFromMainTest(t), "compiler", "test", "fixtures", "resumable_effects", name+".elisa")
		if diagnostics, accepted := analyzeResumableFixture(t, path, &optimization); !accepted {
			t.Fatalf("%s refused:\n%s", name, diagnostics)
		}
	}
}

// The code the compiler writes for a resumable installation places replies and answers
// through Arena, which a user's source may not name.
func TestResumableEffectsInUserSource(t *testing.T) {
	t.Setenv("ELISACORE_STD_INTERNALS", "")
	for _, name := range []string{"borrowed_reply", "generator", "fallible_production", "large_replies"} {
		path := filepath.Join(repoRootFromMainTest(t), "compiler", "test", "fixtures", "resumable_effects", name+".elisa")
		if diagnostics, accepted := analyzeResumableFixture(t, path, nil); !accepted {
			t.Fatalf("%s refused:\n%s", name, diagnostics)
		}
	}
}

// analyzeResumableFixture checks a program and, when run is given, requires that it
// returns zero at that level.
func analyzeResumableFixture(t *testing.T, path string, run *backend.OptimizationLevel) (string, bool) {
	t.Helper()
	source := "include \"std:elisacore_runtime.elisa\"\ninclude \"" + filepath.ToSlash(path) + "\"\n"
	program := filepath.Join(t.TempDir(), "program.elisa")
	if err := os.WriteFile(program, []byte(source), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	var stderr bytes.Buffer
	expanded, err := readSourceWithIncludes(program, map[string]bool{})
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	_, result, ok := analyzeProgram(program, expanded, &stderr)
	if !ok || run == nil {
		return stderr.String(), ok
	}
	executable, cleanup, err := buildNativeExecutable(result, nil, nil, "", *run, backend.DefaultPackedLoweringProfile(), "", false, false, &stderr)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		t.Fatalf("build: %v\n%s", err, stderr.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), s4NativeRunTimeout)
	defer cancel()
	if output, err := exec.CommandContext(ctx, executable).CombinedOutput(); err != nil {
		t.Fatalf("run: %v\n%s", err, output)
	}
	return "", true
}

// The generated test runner grants the effects of the tests it calls, spelled as source.
func TestGeneratorsInsideTests(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "generators_in_tests", `
include "std:generators.elisa"

def naturals(from: i64) -> i64 can Generators::Generate[i64, i64]:
    Generators::Generate[i64, i64].yield(from)
    naturals(from + 1)

@test
def stops_after_ten() -> void:
    can Abort.Panic:
        can Generators::Generate[i64, i64]:
            panic("wrong answer") if first_ten() != -1

def first_ten() -> i64:
    can Generators::Generate[i64, i64] with Generators::Each(fn(value: i64) -> bool => value < 10, -1):
        return naturals(0)
`)
	assertAllPassed(t, exit, stdout, stderr, "stops_after_ten")
}
