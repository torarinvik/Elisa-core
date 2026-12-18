package semantic

import (
	"strings"
	"testing"
)

// A constant index into a view produced by a constant-bounded slice is provably
// in bounds (length is statically known), so it needs no Unsafe.UncheckedIndex
// grant — zero-cost in release, and the watchdog can verify it in debug.
func TestConstIndexIntoConstBoundedSliceIsProven(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "bounded_slice_const_ok.elisa", `def f() -> i32:
    data: i32[16] = zeroed
    s = data[0:8]
    return s[5]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// A runtime index into the same bounded slice is NOT proven and still requires
// the explicit unchecked-index opt-out (proof ends where the index is dynamic).
func TestRuntimeIndexIntoConstBoundedSliceStillGated(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "bounded_slice_runtime.elisa", `def f(i: usize) -> i32:
    data: i32[16] = zeroed
    s = data[0:8]
    return s[i]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "unchecked index requires") {
		t.Fatalf("expected runtime index into bounded slice to remain gated, got:\n%s", allDiagnostics(result))
	}
}

// `get arr[a:b]` is a bounds-checked slice: it needs no unchecked-slice grant,
// and the bounded view it yields carries a static length so a constant inner
// index is zero-cost.
func TestGetSliceIsCheckedAndInnerIndexProven(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "get_slice_ok.elisa", `def f(xs: darray[i32]&) -> i32:
    s = get xs[0:3] else return -1
    return s[0] + s[1] + s[2]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// `get arr[a:b]` with no else propagates absence; the enclosing function must
// return an optional. A constant inner index stays zero-cost.
func TestGetSlicePropagationRequiresOptionalReturn(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "get_slice_prop.elisa", `def f(xs: darray[i32]&) -> i32?:
    s = get xs[0:3]
    return s[1]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// `if arr[a:b] is s:` is a bounds-checked slice binding: it typechecks
// without an unchecked-slice grant, and inside the block the bounded view's
// static length makes constant inner indexing zero-cost.
func TestIfIsSliceBindsBoundedViewAndProvesInnerIndex(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "if_is_slice_ok.elisa", `def f(xs: darray[i32]&) -> i32:
    if xs[0:3] is s:
        return s[0] + s[1] + s[2]
    else:
        return -1
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// A bounded view over a MUTABLE source is writable: `s[i] <- v` is allowed.
func TestMutableBoundedViewAllowsWriteFromMutableSource(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "mut_view_ok.elisa", `def f(xs: mutable darray[i32]&) -> void:
    if xs[0:3] is s:
        s[1] <- 25
`, AnalyzeOptions{EnforceUnsafePermissions: true})
}

// A bounded view over an IMMUTABLE source is read-only: writing through it must
// be rejected (closes the prior view-mutation soundness hole).
func TestBoundedViewRejectsWriteFromImmutableSource(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "mut_view_bad.elisa", `def f(xs: darray[i32]&) -> void:
    if xs[0:3] is s:
        s[1] <- 25
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "cannot assign to read-only view index result") {
		t.Fatalf("expected write through readonly view (immutable source) to be rejected, got:\n%s", allDiagnostics(result))
	}
}

// The same gate applies to a bare slice binding, not just if-let.
func TestBareSliceViewRejectsWriteFromImmutableSource(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "mut_view_bare_bad.elisa", `def f(xs: darray[i32]&) -> void:
    s: view[i32] = xs[0:3]
    s[1] <- 25
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "cannot assign to read-only view index result") {
		t.Fatalf("expected write through bare readonly view (immutable source) to be rejected, got:\n%s", allDiagnostics(result))
	}
}

// An out-of-range constant index must NOT be falsely proven by the static
// length: s[10] into a length-8 view is genuinely out of bounds.
func TestOutOfRangeConstIndexIntoBoundedSliceNotProven(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "bounded_slice_oob.elisa", `def f() -> i32:
    data: i32[16] = zeroed
    s = data[0:8]
    return s[10]
`, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(allDiagnostics(result), "unchecked index requires") {
		t.Fatalf("expected out-of-range constant index to remain gated, got:\n%s", allDiagnostics(result))
	}
}

func TestMutableByteViewAllowsIndexedWrite(t *testing.T) {
	analyzeFunctionAnalysisTestSourceWithOptions(t, "mutable_byte_view.elisa", `def put(data: mutable view[u8]) -> void:
    data[0] <- 25.u8()

def f() -> u8:
    data: mutable u8[2] = zeroed
    put(data[0:2])
    return data[0]
`, AnalyzeOptions{})
}

func TestSpecializedViewRetainsAccessAndBounds(t *testing.T) {
	a := new(Analyzer)
	element := &TypeParamType{Name: "Item"}
	for _, writable := range []bool{false, true} {
		original := &ViewType{Elem: &TypeParamType{Name: "T"}, Mutable: writable, Begin: "lo", End: "hi", Region: "r", SurfaceName: "view"}
		got := a.substituteType(original, map[string]Type{"T": element}, nil, map[string]string{"r": "caller"}, nil).(*ViewType)
		if got.Elem != element || got.Mutable != writable || got.Region != "caller" || got.Begin != "lo" || got.End != "hi" || original.Region != "r" || original.Elem == element {
			t.Fatalf("substituting view changed its access, bounds or template: %+v -> %+v", original, got)
		}
	}
}

func TestViewAccessCannotBeWidenedByGenericCall(t *testing.T) {
	const source = `def fill[T](target: mutable view[T], value: T) -> void:
    target[0] <- value

def run() -> void:
    values: i64[2] = []
    borrowed: view[i64] = values[0:2]
    fill[i64](values[0:2], 1)
    fill[i64](borrowed, 2)
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "view_access.elisa", source, AnalyzeOptions{})
	if all := allDiagnostics(result); strings.Count(all, "expects mutable view[i64], got view[i64]") != 2 {
		t.Fatalf("expected rejection of both read-only arguments, got %s", all)
	}
}

func TestRecordViewWriteThrough(t *testing.T) {
	const source = `struct Buffer:
    values: mutable view[i32]

def put(buffer: Buffer) -> void:
    buffer.values[0] <- 7

def run() -> void:
    data: mutable i32[2] = []
    put(Buffer{values: data[:]})
`
	analyzeFunctionAnalysisTestSourceWithOptions(t, "record_write.elisa", source, AnalyzeOptions{})
	readonly := strings.Replace(source, "mutable i32[2]", "i32[2]", 1)
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "record_readonly.elisa", readonly, AnalyzeOptions{})
	if all := allDiagnostics(result); !strings.Contains(all, "mutable view[i32]") {
		t.Fatalf("expected rejection of a read-only backing slice, got %s", all)
	}
	parenthesized := strings.Replace(source, "mutable view[i32]", "(mutable view[i32])", 1)
	analyzeFunctionAnalysisTestSourceWithOptions(t, "parenthesized_view.elisa", parenthesized, AnalyzeOptions{})
	replaceable := strings.Replace(source, "values: mutable view[i32]", "mutable values: view[i32]", 1)
	result = analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "replaceable_field.elisa", replaceable, AnalyzeOptions{})
	if all := allDiagnostics(result); !strings.Contains(all, "read-only view index result") {
		t.Fatalf("a replaceable field must not grant write access to its elements, got %s", all)
	}
	narrow := strings.Replace(source, "mutable view[i32]", "view[i32]", 1)
	result = analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "record_narrow.elisa", narrow, AnalyzeOptions{})
	if all := allDiagnostics(result); !strings.Contains(all, "read-only view index result") {
		t.Fatalf("expected rejection of a write through a read-only field, got %s", all)
	}
}
