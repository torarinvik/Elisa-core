package semantic

import (
	"strings"
	"testing"
)

// `zeroed` builds a value whose every field is zero, so each struct-field where-refinement the
// value contains must hold for zero, wherever `zeroed` reaches the struct type.
func TestZeroedRejectsFieldRefinementThatExcludesZero(t *testing.T) {
	cases := map[string]string{
		"local": `
def main() -> i64:
    invalid: Positive = zeroed
    return invalid.value
`,
		"nested field": `
struct Holder:
    inner: Positive

def main() -> i64:
    invalid: Holder = zeroed
    return invalid.inner.value
`,
		"call argument": `
def identity(value: Positive) -> Positive:
    return value

def main() -> i64:
    invalid: Positive = identity(zeroed)
    return invalid.value
`,
		"catch arm": `
error Failure:
    Bad

def maybe(flag: i64) -> Positive error[Failure]:
    raise Failure.Bad if flag == 1
    return Positive{value: 1}

def main() -> i64:
    invalid: Positive = catch maybe(1):
        value:
            value
        Failure.Bad:
            zeroed
    return invalid.value
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			src := "struct Positive:\n    value: mutable i64 where value > 0\n" + body
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
				t, "zeroed_field_refinement.elisa", src, AnalyzeOptions{})
			if !strings.Contains(strings.Join(result.Errors(), "\n"), `where refinement on field "value" of Positive is violated`) {
				t.Fatalf("expected zeroed to violate the field refinement; got %q", allDiagnostics(result))
			}
		})
	}
}

// A refinement that zero satisfies keeps `zeroed` valid.
func TestZeroedAcceptsFieldRefinementThatAdmitsZero(t *testing.T) {
	src := `
struct NonNegative:
    value: mutable i64 where value >= 0

struct Holder:
    inner: NonNegative

def accept(value: NonNegative) -> NonNegative:
    return value

def main() -> i64:
    local: NonNegative = zeroed if true else zeroed
    passed: NonNegative = accept(zeroed)
    nested: Holder = zeroed
    return local.value + passed.value + nested.inner.value
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(
		t, "zeroed_field_refinement_valid.elisa", src, AnalyzeOptions{})
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected zero to satisfy the refinement; got %v", errs)
	}
}
