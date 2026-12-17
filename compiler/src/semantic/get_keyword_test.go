package semantic

import (
	"strings"
	"testing"
)

// `get arr[i]` is a bounds-checked container access: with an `else` fallback it
// is total and requires no Unsafe.UncheckedIndex grant.
func TestGetIndexWithElseFallbackIsChecked(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "get_index_else.elisa", `def f(xs: darray[i32]&, i: usize) -> i32:
    return get xs[i] else 0
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// `get opt` without else propagates absence; the enclosing function must return
// an optional.
func TestGetPropagationRequiresOptionalReturn(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "get_prop_bad.elisa", `def f(o: i32?) -> i32:
    return get o
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "get without else") || !strings.Contains(all, "optional") {
		t.Fatalf("expected get-propagation to require optional return; got: %s", all)
	}
}

// `get opt` is legal when the enclosing function returns an optional.
func TestGetPropagationCleanWithOptionalReturn(t *testing.T) {
	analyzeTreeTestSource(t, "get_prop_ok.elisa", `def f(o: i32?) -> i32?:
    x: i32 = get o
    return x
`)
}

// `get value else fallback_value` unwraps an optional with a value fallback.
func TestGetOptionalElseValue(t *testing.T) {
	analyzeTreeTestSource(t, "get_opt_else.elisa", `def f(o: i32?) -> i32:
    return get o else 7
`)
}

// `get arr[i] else return null` attaches the recovery to the `get`, not the
// index, and is a checked access requiring no Unsafe.UncheckedIndex grant.
func TestGetIndexElseReturn(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "get_index_return.elisa", `def f(xs: darray[i32]&, i: usize) -> i32?:
    v: i32 = get xs[i] else return null
    return v
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// A nested fixed-array access must retain its inner array type through the
// struct-field/index chain. The reference initializer is invalid because the
// final access still yields u8[16], not u8&.
func TestGetNestedFixedArrayReferenceMismatch(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "get_nested_fixed_array_ref.elisa", `struct Row:
    raw: mutable u8[16][8]

struct State:
    rows: mutable Row[2]

def bad(state: State&, index: usize, note: usize) -> i32:
    raw: u8& = get state.rows[index].raw[note] else return 0
    return raw.i32()
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, `variable "raw" expects u8&`) || !strings.Contains(all, "got u8[16]") {
		t.Fatalf("expected nested fixed-array reference mismatch; got: %s", all)
	}
}

// `get arr[i]` with no else propagates absence; legal when the function returns
// an optional, and a checked access (no Unsafe.UncheckedIndex grant needed).
func TestGetIndexPropagation(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "get_index_prop.elisa", `def f(xs: darray[i32]&, i: usize) -> i32?:
    v: i32 = get xs[i]
    return v
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// No-laundering regression: a permission-requiring operation buried INSIDE a
// `get` operand must still be seen by the permission-inference walker. Reading a
// mutable global requires Unsafe.MutableGlobal; wrapping it in `get` must not
// launder that obligation away. If the walker failed to recurse into GetExpr,
// the inferred permission set would be empty and this assertion would fail.
func TestGetDoesNotLaunderPermissionThroughWalker(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "get_no_launder_perm.elisa", `
global mutable counter: int? = null

def read_counter() -> int:
    return get counter else 0
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	sym, ok := result.GlobalScope.Lookup("read_counter")
	if !ok {
		t.Fatal("expected read_counter symbol")
	}
	fnType, ok := sym.Type.(*FuncType)
	if !ok {
		t.Fatalf("expected read_counter function type, got %T", sym.Type)
	}
	if got := PermissionRefsString(fnType.PermissionRefs); !strings.Contains(got, "Unsafe.MutableGlobal") {
		t.Fatalf("get laundered the mutable-global permission; expected Unsafe.MutableGlobal in inferred set, got %q", got)
	}
}

// The dynamic-index gate diagnostic teaches the safe alternatives (`get`,
// inline `else`, or the named unsafe opt-out) rather than only naming the
// permission.
func TestUncheckedIndexDiagnosticTeachesGet(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "unchecked_index_teach.elisa", `def f(xs: darray[i32]&, i: usize) -> i32:
    return xs[i]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	all := allDiagnostics(result)
	if !strings.Contains(all, "unchecked index requires") {
		t.Fatalf("expected unchecked-index gate diagnostic, got:\n%s", all)
	}
	if !strings.Contains(all, "`get arr[i]`") || !strings.Contains(all, "`arr[i] else <fallback>`") || !strings.Contains(all, "trusted Unsafe.UncheckedIndex") {
		t.Fatalf("expected teaching hint with get/else/trusted alternatives, got:\n%s", all)
	}
}

func TestGetFallbackUsesOptionalElementType(t *testing.T) {
	analyzeTreeTestSource(t, "get_empty_fallback.elisa", `def size(values: darray[u8]?) -> usize can[Abort.Panic, Memory.Allocate]:
    (get values else []).count
`)
	result := analyzeTreeTestSourceWithSemanticErrors(t, "get_wrong_fallback.elisa", `def size(values: darray[u8]?) -> usize:
    (get values else 7).count
`)
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "get fallback expects darray[u8]") {
		t.Fatalf("expected an incompatible fallback diagnostic, got %s", errors)
	}
}
