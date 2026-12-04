package semantic_test

import (
	"strings"
	"testing"
)

// A struct reached through its module is quoted as the type writes it when it is given the
// wrong number of generic arguments, as the unknown-type message quotes it.
func TestAnalyzeQuotesQualifiedStructAsWrittenInArgumentCount(t *testing.T) {
	src := `module Shapes:
	struct Boxed[T]:
		value: T

def boxed_two(boxed: Shapes::Boxed[u32, u32]) -> u32:
	return 0
`
	_, errs := parseAndAnalyze(t, "qualified_struct_argument_count.elisa", src)
	all := strings.Join(errs, "\n")
	if !strings.Contains(all, "type \"Shapes::Boxed\" expects 1 type arguments, got 2") {
		t.Fatalf("expected the struct quoted as written, got:\n%s", all)
	}
}
