//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// generateHalfFloatTestIR analyzes src and returns its unoptimized LLVM IR.
func generateHalfFloatTestIR(t *testing.T, filename, src string) string {
	t.Helper()
	output, err := GenerateLLVMIRWithOpt(parseAndAnalyzeBackendTest(t, filename, src), OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	return output
}

func TestGenerateLLVMIRLowersF16ToHalf(t *testing.T) {
	output := generateHalfFloatTestIR(t, "half_float_lowering.elisa", `
struct Pair:
	low: f16
	high: f16

def narrowed(value: f32) -> f16:
	return value.f16()

def widened(value: f16) -> f64:
	return value.f64()

def product(pair: Pair) -> f16:
	return pair.low * pair.high

def counted(count: i32) -> f16:
	return count.f16()

def truncated(value: f16) -> i32:
	return value.i32()

def below(value: f16) -> bool:
	return value < 0.1
`)
	for name, want := range map[string]string{
		"narrowed":  "fptrunc float %",
		"widened":   "fpext half %",
		"product":   "fmul half %",
		"counted":   "sitofp i32 %",
		"truncated": "fptosi half %",
		"below":     "fcmp olt half %",
	} {
		if body := funcBody(t, output, name); !strings.Contains(body, want) {
			t.Fatalf("%s: expected %q, got:\n%s", name, want, body)
		}
	}
	if !strings.Contains(output, "define half @narrowed(float") {
		t.Fatalf("expected an f16 result to be an LLVM half, got:\n%s", output)
	}
}
