package semantic

import (
	"strings"
	"testing"
)

// A new semantic Type implementation must not silently inherit a zero-valid
// representation merely because the safety walk has not been updated yet.
type unclassifiedZeroValidityTestType struct{}

func (unclassifiedZeroValidityTestType) String() string { return "FutureRuntimeType" }
func (unclassifiedZeroValidityTestType) isType()        {}

func TestZeroedCannotMaterializeInvalidReferenceRepresentations(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "local reference",
			source: `def bad() -> i64:
	value: i64& = zeroed
	return value
`,
			want: `cannot initialize non-null reference "value" from zeroed`,
		},
		{
			name: "returned reference",
			source: `def bad() -> i64&:
	return zeroed
`,
			want: "zero representation may contain a non-null reference",
		},
		{
			name: "unconstrained generic local",
			source: `def bad[T]() -> T:
	value: T = zeroed
	return value
`,
			want: `cannot initialize aggregate "value" from zeroed: field "T"`,
		},
		{
			name: "generic aggregate field",
			source: `struct Box[T]:
	value: T

def bad[T]() -> Box[T]:
	return zeroed
`,
			want: "zero representation may contain a non-null reference",
		},
		{
			name: "aggregate reference field",
			source: `struct RefBox:
	value: i64&

def bad() -> RefBox:
	return zeroed
`,
			want: "zero representation may contain a non-null reference",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_invalid_representation.elisa", test.source)
			diagnostics := strings.Join(result.Errors(), "\n")
			if !strings.Contains(diagnostics, test.want) {
				t.Fatalf("expected zeroed invalid-representation diagnostic, got:\n%s", diagnostics)
			}
		})
	}
}

// A type that already failed to resolve was reported where it failed. Judging
// `zeroed` against the resulting <invalid> type only added a second, misleading
// diagnostic ("cannot initialize <invalid> from `zeroed`").
func TestZeroedDoesNotCascadeOnUnresolvedType(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "unknown type",
			source: `def f() -> i64:
	region r(64)
	b: Nope @r = zeroed
	destroy r
	return 0
`,
			want: `unknown type "Nope"`,
		},
		{
			name: "rejected set element",
			source: `affine struct Guard:
	id: i64

def f() -> void:
	s: set[Guard] = zeroed
`,
			want: "set elements cannot contain linear handles",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_unresolved_type.elisa", test.source)
			diagnostics := strings.Join(result.Errors(), "\n")
			if !strings.Contains(diagnostics, test.want) {
				t.Fatalf("expected %q, got:\n%s", test.want, diagnostics)
			}
			if strings.Contains(diagnostics, "from `zeroed`") {
				t.Fatalf("zeroed check cascaded on an unresolved type:\n%s", diagnostics)
			}
		})
	}
}

func TestZeroedStillSupportsNullableReferencesAndEmptyContainers(t *testing.T) {
	analyzeTreeTestSource(t, "zeroed_valid_representation.elisa", `def maybe() -> i64&?:
	return zeroed

def empty[T]() -> darray[T]:
	values: darray[T] = zeroed
	return values

def empty_view[T]() -> view[T]:
	return zeroed

def identity[T](value: T) -> T:
	return value
`)
}

func TestZeroedUnknownGenericInstanceFailsClosed(t *testing.T) {
	analyzer := &Analyzer{}
	unknownLayouts := []Type{
		&GenericInstanceType{Name: "Unresolved", Args: []Type{&BuiltinType{Name: "i64"}}},
		&GenericInstanceType{Name: "OpaqueGeneric", Base: &OpaqueType{Name: "OpaqueGeneric"}, Args: []Type{&BuiltinType{Name: "i64"}}},
	}
	for _, typ := range unknownLayouts {
		if !analyzer.zeroedTypeHasInvalidRepresentation(typ) {
			t.Errorf("zeroed validity analysis treated unknown generic layout %s as valid", typ)
		}
		if !analyzer.zeroedTypeContainsSView(typ) {
			t.Errorf("sview validity analysis treated unknown generic layout %s as sview-free", typ)
		}
	}
}

func TestZeroedUnknownTypeFormsFailClosed(t *testing.T) {
	analyzer := &Analyzer{}
	unknownTypes := []Type{
		unclassifiedZeroValidityTestType{},
		&BuiltinType{Name: "FutureBuiltin"},
		(*DArrayType)(nil),
	}
	for _, typ := range unknownTypes {
		if !analyzer.zeroedTypeHasInvalidRepresentation(typ) {
			t.Errorf("zeroed validity analysis treated unclassified type %T (%s) as valid", typ, typ)
		}
		if !analyzer.zeroedTypeContainsSView(typ) {
			t.Errorf("sview validity analysis treated unclassified type %T (%s) as sview-free", typ, typ)
		}
	}
}

func TestOpaqueHandleZeroIsNotMisclassifiedAsSView(t *testing.T) {
	analyzer := &Analyzer{}
	handle := &OpaqueType{Name: "LLVMValueRef"}
	if analyzer.zeroedTypeContainsSView(handle) {
		t.Fatal("opaque pointer handle cannot contain an inline sview")
	}
	if !analyzer.zeroedTypeHasInvalidRepresentation(handle) {
		t.Fatal("zeroed non-null opaque handle still requires an explicit validity proof")
	}
}

func TestOpaqueHandleZeroNeedsAnExplicitUnsafeBoundary(t *testing.T) {
	safe := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_opaque_handle_safe.elisa", `extern LLVMValueRef

def bad() -> LLVMValueRef:
	return zeroed
`)
	safeDiagnostics := strings.Join(safe.Errors(), "\n")
	if !strings.Contains(safeDiagnostics, "zero representation may contain a non-null reference") {
		t.Fatalf("safe opaque-handle zeroing must remain rejected, got:\n%s", safeDiagnostics)
	}
	if strings.Contains(safeDiagnostics, "cannot construct an `sview`") {
		t.Fatalf("opaque pointer handle was misclassified as an sview, got:\n%s", safeDiagnostics)
	}

	analyzeTreeTestSource(t, "zeroed_opaque_handle_trusted.elisa", `extern LLVMValueRef

def raw_handle() -> LLVMValueRef:
	trusted Unsafe.PointerCast:
		return zeroed
`)
}

// A type parameter may be instantiated with a non-null reference, so `zeroed` is no valid value
// for an unknown T: the placeholder is refused whether or not it is written before a read
// (Stage1 docs/language/memory_and_ownership/zero-filled-arrays.md).
func TestZeroedGenericPlaceholderIsRefused(t *testing.T) {
	for name, source := range map[string]string{
		"read": "def bad[T]() -> T:\n\tvalue: T = zeroed\n\treturn value\n",
		"written before read": "def bad[T](seed: T) -> T:\n\tmutable value: T = zeroed\n\tvalue <- seed\n\treturn value\n",
	} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_generic_placeholder.elisa", source)
		diagnostics := strings.Join(result.Errors(), "\n")
		if !strings.Contains(diagnostics, `cannot initialize aggregate "value" from zeroed: field "T" requires a valid non-null value`) {
			t.Fatalf("%s: expected the generic zeroed placeholder to be refused, got:\n%s", name, diagnostics)
		}
	}
}

func TestZeroedGenericAggregateWithReferenceFieldIsRejected(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_generic_reference_aggregate.elisa", `struct Box[T]:
	value: T

def bad() -> Box[i64&]:
	return zeroed
`)
	diagnostics := strings.Join(result.Errors(), "\n")
	if !strings.Contains(diagnostics, "zero representation may contain a non-null reference") {
		t.Fatalf("expected concrete generic aggregate reference to be rejected, got:\n%s", diagnostics)
	}
}

func TestZeroedNestedGenericAggregateWithValidConcreteFields(t *testing.T) {
	analyzeTreeTestSource(t, "zeroed_nested_generic_valid.elisa", `struct Atomic[T]:
	value: T

struct Cell[T]:
	slot: Atomic[T]

global mutable cell: Cell[i32] = zeroed
`)
}

func TestZeroedCannotCreateNestedSView(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_nested_sview.elisa", `struct ViewBox:
	view: sview

def bad() -> ViewBox:
	return zeroed
`)
	diagnostics := strings.Join(result.Errors(), "\n")
	if !strings.Contains(diagnostics, "`zeroed` cannot construct an `sview`") {
		t.Fatalf("expected nested sview zeroing to be rejected, got:\n%s", diagnostics)
	}
}

func TestZeroedInactiveReferenceStorageRequiresExplicitUnsafeBoundary(t *testing.T) {
	analyzeTreeTestSource(t, "zeroed_trusted_inactive_storage.elisa", `struct Slot[T]:
	value: T

def inactive[T]() -> Slot[T]:
	trusted Unsafe.PointerCast:
		return zeroed
`)

	result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_trusted_sview.elisa", `struct Slot:
	value: sview

def invalid() -> Slot:
	trusted Unsafe.PointerCast:
		return zeroed
`)
	diagnostics := strings.Join(result.Errors(), "\n")
	if !strings.Contains(diagnostics, "`zeroed` cannot construct an `sview`") {
		t.Fatalf("trusted raw-storage boundary must not waive the sview invariant, got:\n%s", diagnostics)
	}
}

func TestZeroedComparisonAfterUnrelatedError(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "zeroed_comparison.elisa", `def broken() -> i32:
    missing_name

def check(inst: cstr, n: i32) -> bool:
    if inst == zeroed or n == 0:
        return true
    n != 0 and inst != zeroed
`)
	errors := result.Errors()
	if len(errors) != 1 || !strings.Contains(errors[0], "missing_name") {
		t.Fatalf("expected only the unresolved name, got %v", errors)
	}
}
