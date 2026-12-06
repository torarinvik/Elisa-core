//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A view bound from a value block (a `match` written as a binding's value) depends on the
// regions its arms' values depend on; using it after the region is destroyed dangles.

func matchValueViewSource(after string) string {
	return `enum Choice:
    First
    Second

def first(buf: darray[u8]) -> sview:
    return buf.as_sview()

def main() -> i64 can[Abort.Panic, Memory.Allocate, Memory.Release]:
    region scratch(64):
        values: mutable darray[u8] @scratch = [65.u8(), 0.u8()]
        choose_first: Choice = Choice.First
        borrowed: sview =
            match choose_first:
                Choice.First:
                    first(values)
                Choice.Second:
                    first(values)
` + after
}

func TestMatchValueViewAfterDestroyRejected(t *testing.T) {
	source := matchValueViewSource(`        destroy scratch
        return borrowed[0].i64()
`)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "match_value_view_after_destroy.elisa", source)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, `value "borrowed" cannot be used: region dependency facts were invalidated by destroy of region "scratch"`) {
		t.Fatalf("want the use after destroy rejected, got: %s", joined)
	}
}

func TestMatchValueViewBeforeDestroyAccepted(t *testing.T) {
	source := matchValueViewSource(`        result: i64 = borrowed[0].i64()
        destroy scratch
        return result
`)
	result := analyzeFunctionAnalysisTestSource(t, "match_value_view_before_destroy.elisa", source)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("must be allowed, got: %s", strings.Join(errs, "\n"))
	}
}

// An arm-local binding shadows the outer one its tail would otherwise name.
func TestMatchValueArmShadowAccepted(t *testing.T) {
	source := `struct Scalar:
    value: i64

struct Handles:
    value: darray[i64]

def copy_shadow() -> i64 can[Memory.Allocate, Abort.Panic]:
    region scratch(4096):
        values: mutable darray[i64] = []
        values.push(41)
        box: Handles = Handles{value: values}
        return match 1:
            _:
                box: Scalar = Scalar{value: 7}
                box.value
`
	result := analyzeFunctionAnalysisTestSource(t, "match_value_arm_shadow.elisa", source)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("must be allowed, got: %s", strings.Join(errs, "\n"))
	}
}
