package semantic

import (
	"strings"
	"testing"
)

// A call through a function-typed parameter names the parameter, not the type's "func".
func TestCallThroughFunctionParameterNamesParameter(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "function_parameter_callee.elisa", `
def apply(h: fn(i64) -> i64 can[Memory], n: i64) -> i64 can[Memory]:
    return h(n)
`, AnalyzeOptions{})
	diagnostics := allDiagnostics(result)
	if !strings.Contains(diagnostics, `call to "h" requires can[Memory]`) || strings.Contains(diagnostics, `"func"`) {
		t.Fatalf(`expected the effect diagnostic to name "h"; got %q`, diagnostics)
	}
}

// Argument diagnostics on a call through a function-typed parameter name the parameter too.
func TestArgumentDiagnosticsThroughFunctionParameterNameParameter(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "function_parameter_arguments.elisa", `
def apply(h: fn(i64) -> i64) -> i64:
    a: i64 = h(true)
    b: i64 = h(1, 2)
    return a + b
`, AnalyzeOptions{})
	diagnostics := allDiagnostics(result)
	for _, want := range []string{`argument 1 to "h" expects i64, got bool`, `function "h" expects 1 arguments, got 2`} {
		if !strings.Contains(diagnostics, want) {
			t.Fatalf("expected %q; got %q", want, diagnostics)
		}
	}
}
