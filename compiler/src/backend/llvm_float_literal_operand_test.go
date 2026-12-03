//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// A float literal takes the type of the float operand it meets, in a comparison and in the
// receiver of a conversion as much as in a declaration; beside an integer it stays an f64.
func TestGenerateLLVMIRGivesFloatLiteralTheTypeOfItsFloatOperand(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "float_literal_operand_type.elisa", `
def below(value: f32) -> bool:
	return value < 0.1

def widened(value: f32) -> f64:
	return (value * 3.0).f64()

def counted(count: i64) -> f64:
	return (count * 0.5).f64()
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	for name, want := range map[string]string{
		"below":   "fcmp olt float %",
		"widened": "fmul float %",
		"counted": "fmul double %",
	} {
		if body := funcBody(t, output, name); !strings.Contains(body, want) {
			t.Fatalf("%s: expected %q, got:\n%s", name, want, body)
		}
	}
}
