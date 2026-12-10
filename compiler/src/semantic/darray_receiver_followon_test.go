//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A growing call on a receiver that cannot be written reports the receiver once; no
// region error follows on the same call.
func TestReadonlyDarrayReceiverReportedOnce(t *testing.T) {
	source := `struct RefHolder:
    r: darray[i64]&
def push_through_field(h: RefHolder) -> void:
    h.r.push(1)
def terminate(bs: darray[u8]&) -> void:
    c: cstr = bs.as_cstr()
def main() -> i32:
    return 0
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "readonly_darray_receiver.elisa", source)
	errs := result.Errors()
	joined := strings.Join(errs, "\n")
	if len(errs) != 2 || !strings.Contains(joined, "darray push requires a mutable darray receiver") || !strings.Contains(joined, "darray cstr requires a mutable darray receiver") {
		t.Fatalf("want only the two receiver errors, got: %s", joined)
	}
}
