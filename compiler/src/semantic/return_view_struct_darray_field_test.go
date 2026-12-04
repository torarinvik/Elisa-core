package semantic

import (
	"strings"
	"testing"
)

const returnViewFrameLocal = "contains a reference into function-local storage"

// A byte view of a by-value struct local's darray field borrows the darray's buffer, which a
// view-returning function allocates in its caller's arena; it outlives the frame.
func TestReturnViewOfStructLocalDArrayFieldIsAccepted(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "struct_field_view_return.elisa", `struct HU:
    bytes: mutable darray[u8]

def mk() -> sview:
    h: mutable HU = HU{bytes: [65.u8(), 65.u8()]}
    v: sview = h.bytes.as_sview()
    return v
`)
	if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, returnViewFrameLocal) {
		t.Fatalf("expected the field view return to be accepted, got:\n%s", all)
	}
}

// The neighbouring plain darray local keeps its frame-local borrow.
func TestReturnViewOfPlainDArrayLocalIsStillRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "plain_view_return.elisa", `def mk() -> sview:
    bytes: mutable darray[u8] = [66.u8(), 66.u8()]
    return bytes.as_sview()
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, returnViewFrameLocal) {
		t.Fatalf("expected the plain local view return to be rejected, got:\n%s", all)
	}
}
