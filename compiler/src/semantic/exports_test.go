package semantic

import (
	"strings"
	"testing"
)

func TestAnalyzeRejectsDuplicateExportName(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "duplicate_export_name.elisa", `
def keep() -> i64:
    return 1

export fn api() -> i64 = keep
export fn api() -> i64 = keep
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, DuplicateExportNameMessage("api")) {
		t.Fatalf("expected duplicate export name diagnostic, got:\n%s", all)
	}
}

func TestAnalyzeRejectsUndefinedExportTarget(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "undefined_export_target.elisa", `
export fn api() -> i64 = missing_target
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, UndefinedExportTargetMessage("missing_target")) {
		t.Fatalf("expected undefined export target diagnostic, got:\n%s", all)
	}
}

func TestAnalyzeAcceptsExportTargetWithRenamedParameterNames(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "renamed_export_parameters.elisa", `
def implementation(left: i64, right: i64) -> i64:
    return left + right

export fn public_api(first: i64, second: i64) -> i64 = implementation
`)
}

// A view parameter crosses as `T *data, size_t len`, but a view cannot be an export's result:
// C has no type for one.
func TestAnalyzeExportViews(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "export_view_parameter.elisa", `
def total(values: view[f32]) -> f32:
    for value in values |sum: f32 = 0.0| -> sum:
        sum <- sum + value

export fn sum_values(values: view[f32]) -> f32 = total
`)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "export_view_return.elisa", `
def front(values: view[f32]) -> view[f32]:
    values[0:1]

export fn first_value(values: view[f32]) -> view[f32] = front
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, ExportViewReturnMessage("first_value")) {
		t.Fatalf("expected the view return refusal, got:\n%s", all)
	}
}
