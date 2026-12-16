package semantic

import (
	"strings"
	"testing"
)

// Each alternative inside a payload pattern is checked like a pattern written alone. Only the
// first one was, so a later one could have any type and reached lowering without its own.
func TestNestedLiteralAlternativesAreAllChecked(t *testing.T) {
	for _, test := range []struct{ pattern, want string }{
		{`1 | -3`, ""},
		{`-3 | -4 | 5`, ""},
		{`"one" | 1`, "cannot compare static u8& against i32"},
		{`1 | "one"`, "cannot compare static u8& against i32"},
		{`1 | 2 | "one"`, "cannot compare static u8& against i32"},
	} {
		t.Run(test.pattern, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "nested_literal_alternatives.elisa", `
enum Token:
    Number(value: i32, negative: bool)
    End

def classify(token: Token) -> i64:
    return match token:
        Token.Number(`+test.pattern+`, true): 1
        _: 2
`)
			got := strings.Join(result.Errors(), "\n")
			if test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Fatalf("errors %q, want %q", got, test.want)
			}
		})
	}
}
