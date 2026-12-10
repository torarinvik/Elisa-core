package semantic

import (
	"strings"
	"testing"
)

// A value conversion on a reference to a number (`r.i64()`, `r.u8()`) reads the referenced
// value, so it casts no pointer and needs no Unsafe.PointerCast grant.
func TestValueConversionThroughNumericReferenceIsNotPointerCast(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "reference_value_conversion.elisa", `
def widen(r: u8&) -> i64:
    return r.i64()

def narrow(r: i64&) -> u8:
    return r.u8()
`, AnalyzeOptions{})
	if diagnostics := allDiagnostics(result); strings.Contains(diagnostics, "pointer cast") {
		t.Fatalf("expected no pointer-cast diagnostic for a value conversion through a reference; got %q", diagnostics)
	}
}

// An explicit `.cast[i64]` on a reference reinterprets its address and `.uintptr()` keeps the
// address bits, so both remain pointer casts.
func TestAddressCastsOfNumericReferenceStillNeedPointerCastGrant(t *testing.T) {
	for name, body := range map[string]string{
		"explicit_cast": "    return r.cast[i64]\n",
		"uintptr":       "    _ = r.uintptr()\n    return 0\n",
	} {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "reference_address_"+name+".elisa", "def address(r: u8&) -> i64:\n"+body, AnalyzeOptions{})
		if diagnostics := allDiagnostics(result); !strings.Contains(diagnostics, "pointer cast requires can[Unsafe]") {
			t.Fatalf("%s: expected a pointer-cast diagnostic; got %q", name, diagnostics)
		}
	}
}
