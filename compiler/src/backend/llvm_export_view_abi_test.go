//go:build cgo

package backend

import (
	"strings"
	"testing"
)

const exportViewSource = `
def total(values: view[f32]) -> f32:
    for value in values |sum: f32 = 0.0| -> sum:
        sum <- sum + value

def scale(values: mutable view[f32], factor: f32) -> void:
    for index in 0..<values.len:
        values[index] <- values[index] * factor

export fn sum_values(values: view[f32]) -> f32 = total
export fn scale_values(values: mutable view[f32], factor: f32) -> void = scale
`

// A `view[T]` parameter of an export crosses as two C parameters, `T *data, size_t len`, and
// the header says so: const for a read-only view, with <stddef.h> for size_t. docs/07.
func TestExportViewParamsCrossAsPointerAndLength(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "export_view_split.elisa", exportViewSource)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("fixture must analyze, got:\n%s", strings.Join(errs, "\n"))
	}
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, want := range []string{
		"define float @sum_values(ptr %0, i64 %1)",
		"define void @scale_values(ptr %0, i64 %1, float %2)",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("expected %q in IR, got:\n%s", want, output)
		}
	}
	header, err := GenerateCHeader(result)
	if err != nil {
		t.Fatalf("GenerateCHeader returned error: %v", err)
	}
	for _, want := range []string{
		"#include <stddef.h>\n#include <stdint.h>\n",
		"float sum_values(const float *arg0, size_t arg0_len);",
		"void scale_values(float *arg0, size_t arg0_len, float arg1);",
	} {
		if !strings.Contains(header, want) {
			t.Fatalf("expected %q in the header, got:\n%s", want, header)
		}
	}
}
