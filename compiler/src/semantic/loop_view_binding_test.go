package semantic

import (
	"strings"
	"testing"
)

func TestLoopViewBinding(t *testing.T) {
	for _, tc := range []struct{ source, accumulator, body, want string }{
		{"view[i64]", "view[i64]", "read <- source[1:]", ""},
		{"mutable view[i64]", "mutable view[i64]", "read[0] <- 4", ""},
		{"view[i64]", "mutable view[i64]", "read[0] <- 4", "expects mutable view[i64]"},
		{"mutable view[i64]", "view[i64]", "read[0] <- 4", "read-only"},
	} {
		program := "def visit(source: " + tc.source + ") -> void can Abort.Panic:\n    for index in 0..<1 |read: " + tc.accumulator + " = source|:\n        " + tc.body + "\n"
		result := analyzeTreeTestSourceWithSemanticErrors(t, "loop_view_binding.elisa", program)
		got := strings.Join(result.Errors(), "\n")
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", program, got, tc.want)
		}
	}
}
