//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// The low bit of a function value marks a closure, so x86 code, which LLVM may
// start at any byte, needs an even address for every function defined here.
func TestX86FunctionsKeepTheClosureTagBitClear(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "function_tags.elisa", `
def nothing() -> void:
    pass

def call(action: fn(i32) -> i32, value: i32) -> i32:
    nothing()
    action(value)

def twice(value: i32) -> i32:
    value * 2

def main() -> i32:
    offset: i32 = 3
    call(twice, 1) + call(fn(value: i32) => value + offset, 1)
`)
	for _, target := range []struct {
		triple  string
		aligned bool
	}{
		{"x86_64-unknown-linux-gnu", true},
		{"x86_64-apple-macosx14.0.0", true},
		{"aarch64-unknown-linux-gnu", false},
	} {
		ir, err := GenerateLLVMIRWithOptAndPackedLoweringProfileForTarget(result, OptimizationLevel0, DefaultPackedLoweringProfile(), target.triple)
		if err != nil {
			t.Fatalf("%s: %v", target.triple, err)
		}
		defined := 0
		for _, line := range strings.Split(ir, "\n") {
			if !strings.HasPrefix(line, "define ") {
				continue
			}
			defined++
			if aligned := strings.Contains(line, " align 2 {"); aligned != target.aligned {
				t.Errorf("%s: aligned = %t, want %t: %s", target.triple, aligned, target.aligned, line)
			}
		}
		if defined < 5 {
			t.Errorf("%s: %d functions defined, want at least 5", target.triple, defined)
		}
	}
}
