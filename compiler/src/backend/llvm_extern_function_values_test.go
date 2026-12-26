//go:build cgo

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readExternFunctionValuesProgram(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("testdata", "extern_function_values.elisa"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

// On x86 the address of a C function is that of its forwarder everywhere but in a direct
// call. Other targets use the C function itself and define no forwarder.
func TestExternFunctionValuesUseForwardersOnX86(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "extern_function_values.elisa", readExternFunctionValuesProgram(t))
	for _, target := range []struct {
		triple   string
		forwards bool
	}{
		{"x86_64-unknown-linux-gnu", true},
		{"x86_64-apple-macosx14.0.0", true},
		{"i686-unknown-linux-gnu", true},
		{"aarch64-unknown-linux-gnu", false},
		{"arm64-apple-macosx14.0.0", false},
	} {
		ir, err := GenerateLLVMIRWithOptAndPackedLoweringProfileForTarget(result, OptimizationLevel0, DefaultPackedLoweringProfile(), target.triple)
		if err != nil {
			t.Fatalf("%s: %v", target.triple, err)
		}
		if !target.forwards {
			if strings.Contains(ir, externValuePrefix) {
				t.Errorf("%s: forwards an extern function needlessly", target.triple)
			}
			continue
		}
		for _, name := range []string{"c_add_one", "c_add_many", "c_triple", "c_add_floats", "c_weigh", "c_ramp"} {
			if count := strings.Count(ir, "define linkonce void @"+externValuePrefix+name+"(...)"); count != 1 {
				t.Errorf("%s: %d forwarders of %s, want 1", target.triple, count, name)
			}
			if strings.Contains(ir, "ptr @"+name) {
				t.Errorf("%s: the address of %s itself is still used", target.triple, name)
			}
		}
		if !strings.Contains(ir, "call i32 @c_add_one(i32 1)") {
			t.Errorf("%s: a direct call does not reach c_add_one itself", target.triple)
		}
		if strings.Contains(ir, externValuePrefix+"c_odd_addresses") {
			t.Errorf("%s: a function that is only called has a forwarder", target.triple)
		}
	}
}

// Links the program with C functions of which some start at an odd address. It returns the
// number of the first failing check, and crashes when such a function is taken for a closure.
func TestExternFunctionValuesAtOddAddresses(t *testing.T) {
	var triple string
	var clangTarget []string
	switch {
	case runtime.GOOS == "darwin":
		triple = "x86_64-apple-macosx14.0.0"
		clangTarget = []string{"-arch", "x86_64", "-mmacosx-version-min=14.0"}
		if exec.Command("arch", "-x86_64", "/usr/bin/true").Run() != nil {
			t.Skip("this Mac runs no x86 programs")
		}
	case runtime.GOOS == "linux" && runtime.GOARCH == "amd64":
		triple = "x86_64-unknown-linux-gnu"
	default:
		t.Skip("needs an x86 host")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang unavailable")
	}
	t.Setenv("ELISACORE_PARALLEL_IR", "1")
	for _, build := range []struct {
		name        string
		level       OptimizationLevel
		partitioned bool
	}{
		{"O0", OptimizationLevel0, false},
		{"O2", OptimizationLevel2, false},
		{"partitioned", OptimizationLevel0, true},
	} {
		t.Run(build.name, func(t *testing.T) {
			result := parseAndAnalyzeBackendTest(t, "extern_function_values.elisa", readExternFunctionValuesProgram(t))
			dir := t.TempDir()
			object := filepath.Join(dir, "program.o")
			options := LLVMObjectEmitOptions{OptLevel: build.level, TargetTriple: triple, Serial: !build.partitioned}
			if build.partitioned {
				session := NewIncrementalObjectSession(2, 32<<20)
				session.minWeight = 0
				err = session.WriteObject(result, object, options)
			} else {
				err = WriteLLVMObjectFileWithOptions(result, object, options)
			}
			if err != nil {
				t.Fatal(err)
			}
			// The program allocates nothing; these only satisfy the linker.
			runtimeStubs := filepath.Join(dir, "runtime.c")
			if err := os.WriteFile(runtimeStubs, []byte("void arena_free(void *arena) { (void)arena; }\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			executable := filepath.Join(dir, "program")
			arguments := append([]string{"-Oz"}, clangTarget...)
			arguments = append(arguments, filepath.Join("testdata", "extern_function_values.c"), runtimeStubs, object, "-o", executable)
			if output, err := exec.Command(clang, linkArguments(arguments...)...).CombinedOutput(); err != nil {
				t.Fatalf("link: %v\n%s", err, output)
			}
			if output, err := exec.Command(executable).CombinedOutput(); err != nil {
				t.Fatalf("run: %v\n%s", err, output)
			}
		})
	}
}
