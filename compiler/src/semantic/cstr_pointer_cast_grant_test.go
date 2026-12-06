package semantic

import (
	"strings"
	"testing"
)

// A `.cast[cstr]` of an address invents the C string's NUL-terminated invariant, so it needs
// an explicit Unsafe.PointerCast grant even when unsafe enforcement is otherwise a warning.
func TestReferenceCastToCStringRequiresUnsafeGrant(t *testing.T) {
	ungranted := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cstr_pointer_cast.elisa", `
def forge() -> i64:
    byte: u8 = 65.u8()
    text: cstr = (&byte).cast[cstr]
    return 0
`, AnalyzeOptions{})
	if !strings.Contains(strings.Join(ungranted.Errors(), "\n"), "requires can[Unsafe]") {
		t.Fatalf("expected an ungranted cstr cast to be an error; got %q", allDiagnostics(ungranted))
	}
	granted := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cstr_pointer_cast_granted.elisa", `
def forge() -> i64:
    byte: u8 = 65.u8()
    trusted Unsafe.PointerCast:
        text: cstr = (&byte).cast[cstr]
    return 0
`, AnalyzeOptions{})
	if errs := granted.Errors(); len(errs) != 0 {
		t.Fatalf("expected the granted cstr cast to be accepted; got %v", errs)
	}
}

// A signature that declares Unsafe.PointerCast keeps the cast under the ordinary pointer-cast
// rule rather than the always-error one.
func TestReferenceCastToCStringInDeclaringFunctionIsNotForced(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cstr_pointer_cast_declared.elisa", `
def forge() -> i64 can[Unsafe.PointerCast]:
    byte: u8 = 65.u8()
    text: cstr = (&byte).cast[cstr]
    return 0
`, AnalyzeOptions{})
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected the declared cstr cast to stay a default-mode warning; got %v", errs)
	}
}

// A reference handed back by foreign code (`getenv`) is not program storage: casting it keeps
// the ordinary default-mode pointer-cast warning.
func TestForeignReferenceCastToCStringIsNotForced(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "cstr_foreign_cast.elisa", `
extern getenv(name: cstr) -> u8&?

def flag() -> bool:
    if getenv("FLAG") is value:
        return value.cast[cstr] == "1"
    return false
`, AnalyzeOptions{})
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a foreign reference cast to stay a default-mode warning; got %v", errs)
	}
}
