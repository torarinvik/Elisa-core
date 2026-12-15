package semantic

import (
	"strings"
	"testing"
)

func TestAnalyzeStaticInterfaceZeroArgMethodCall(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "static_interface_zero_arg.elisa", `
struct BuilderTag:
    tag: int

protocol Builder:
    type State
    def state() -> State

impl Builder for BuilderTag:
    type State = int

    def state() -> int:
        return 1

def build[B: Builder]() -> B.State:
    return B.state()
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestAnalyzeStaticInterfaceZeroArgMethodCallWithAssociatedLocal(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "static_interface_zero_arg_local.elisa", `
struct BuilderTag:
    tag: int

protocol Builder:
    type State
    def state() -> State

impl Builder for BuilderTag:
    type State = int

    def state() -> int:
        return 1

def build[B: Builder]() -> B.State:
    value: B.State = B.state()
    return value
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestAnalyzeSpanAlgebraUsesSpanLikeProtocol(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "spanlike_protocol.elisa", `
struct Span:
    start: i64
    end: i64

protocol SpanLike:
    type Range
    def combine(left: Range, right: Range) -> Range

impl SpanLike for Span:
    type Range = Span

    def combine(left: Span, right: Span) -> Span:
        return Span{start: left.start, end: right.end}

def join(left: Span, right: Span) -> Span:
    return left + right
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestAnalyzeStaticInterfaceExplicitSpecializationWithBoundTypeParam(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "static_interface_bound_forward.elisa", `
struct BuilderTag:
    tag: int

protocol Builder:
    type State
    def state() -> State

impl Builder for BuilderTag:
    type State = int

    def state() -> int:
        return 1

def inner[B: Builder]() -> B.State:
    return B.state()

def outer[B: Builder]() -> B.State:
    return inner[B]()
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestAnalyzeDerivedNullBuilderSynthesizesMissingMethods(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "derived_null_builder.elisa", `
struct SinkBuilder:
    tag: int

protocol Sink:
    type Node
    def make(value: int) -> Node
    def touch(node: Node)

@derive(null_builder)
impl Sink for SinkBuilder:
    type Node = int

def entry() -> int:
    value: int = SinkBuilder.make(7)
    SinkBuilder.touch(value)
    return value
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
	impl, ok := LookupStaticImpl(result.StaticImpls, "Sink", result.NamedTypes["SinkBuilder"])
	if !ok || impl == nil {
		t.Fatal("expected derived impl for Sink/SinkBuilder")
	}
	if impl.Methods["make"] == nil {
		t.Fatal("expected derived impl method symbol for make")
	}
	if impl.Methods["touch"] == nil {
		t.Fatal("expected derived impl method symbol for touch")
	}
}

func TestAnalyzeStaticInterfaceTupleReturnAndDestructure(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "static_interface_tuple_return.elisa", `
struct BuilderTag:
    tag: int

protocol Builder:
    type Node
    def make(value: int) -> Node

impl Builder for BuilderTag:
    type Node = int

    def make(value: int) -> int:
        return value

def build_pair[B: Builder](value: int) -> (node: B.Node, checksum: int):
    return B.make(value), value

def use_pair[B: Builder](value: int) -> B.Node:
    built = build_pair[B](value)
    node, checksum = built
    _ = checksum
    return node
`)

	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestAnalyzeStaticInterfaceRejectsUnknownInterface(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "static_interface_unknown.elisa", `
struct BuilderTag:
    tag: int

impl MissingBuilder for BuilderTag:
    def state() -> int:
        return 1
`)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, UnknownInterfaceMessage("MissingBuilder")) {
		t.Fatalf("expected unknown interface diagnostic, got:\n%s", joined)
	}
}

func TestAnalyzeProtocolCanRequireCastMethod(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "protocol_cast_requirement.elisa", `
protocol Str:
    def __cast__(self: Self) -> cstr can[Memory.Allocate, Console.Format, Abort.Panic]

struct Label:
    text: cstr

impl Str for Label:
    def __cast__(self: Label) -> cstr can[Memory.Allocate, Console.Format, Abort.Panic]:
        return self.text

def read[T: Str](value: T) -> cstr can[Memory.Allocate, Console.Format, Abort.Panic]:
    return T.__cast__(value) can Memory.Allocate, Console.Format, Abort.Panic
`)
	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

func TestTargetNamedProtocolCastPreservesLocalGrantAndCallerRow(t *testing.T) {
	for _, granted := range []bool{false, true} {
		body := "return value.cstr()"
		if granted {
			body += " can Console.Format"
		}
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "target_named_protocol_cast.elisa", `
protocol Str:
    def __cast__(self: Self) -> cstr can[Console.Format]

def format[T: Str](value: T) -> cstr:
    `+body+`
`, AnalyzeOptions{})
		all := allDiagnostics(result)
		missing := strings.Contains(all, "explicit local effect grant")
		if missing == granted {
			t.Fatalf("granted=%v: unexpected local cast grant diagnostics:\n%s", granted, all)
		}
		sym, ok := result.GlobalScope.Lookup("format")
		if !ok {
			t.Fatal("expected format symbol")
		}
		fn, ok := sym.Type.(*FuncType)
		if !ok {
			t.Fatalf("expected format function type, got %T", sym.Type)
		}
		if got := PermissionRefsString(fn.PermissionRefs); got != " can[Console.Format]" {
			t.Fatalf("target-named protocol cast must retain its caller effect, got %q", got)
		}
	}
}

// TestAnalyzeAssociatedTypeBindingConformsAndResolves covers the canonical
// associated-type story: a protocol declares `type Elem`, its method signatures
// reference Elem, and a conforming impl binds Elem to a concrete type. The impl
// must conform (its `get`/`size` signatures must match `Elem`->i64) and a call
// site through the type-param bound must resolve `-> Elem` to the impl's binding.
func TestAnalyzeAssociatedTypeBindingConformsAndResolves(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "assoc_container.elisa", `
struct IntBuf:
    n: i64

protocol Container:
    type Elem
    def get(self: Self, i: i64) -> Elem
    def size(self: Self) -> i64

impl Container for IntBuf:
    type Elem = i64

    def get(self: IntBuf, i: i64) -> i64:
        return self.n

    def size(self: IntBuf) -> i64:
        return self.n

def first[C: Container](c: C) -> C.Elem:
    return C.get(c, 0)
`)
	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors: %v", result.Errors())
	}
}

// TestAnalyzeAssociatedTypeMissingBindingErrors verifies that an impl which omits
// a binding for one of the protocol's associated types is a conformance error.
func TestAnalyzeAssociatedTypeMissingBindingErrors(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "assoc_missing.elisa", `
struct IntBuf:
    n: i64

protocol Container:
    type Elem
    def size(self: Self) -> i64

impl Container for IntBuf:
    def size(self: IntBuf) -> i64:
        return self.n
`)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, "missing associated type \"Elem\"") {
		t.Fatalf("expected missing-associated-type diagnostic, got:\n%s", joined)
	}
}

// TestAnalyzeAssociatedTypeSignatureMismatchErrors verifies that the protocol's
// `-> Elem` resolves to the impl's binding (i64) for conformance checking: an impl
// method whose return type disagrees with the resolved associated type is rejected.
func TestAnalyzeAssociatedTypeSignatureMismatchErrors(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "assoc_mismatch.elisa", `
struct IntBuf:
    n: i64

protocol Container:
    type Elem
    def get(self: Self, i: i64) -> Elem

impl Container for IntBuf:
    type Elem = i64

    def get(self: IntBuf, i: i64) -> bool:
        return true
`)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, "expects") || !strings.Contains(joined, "get") {
		t.Fatalf("expected signature-mismatch diagnostic for resolved associated type, got:\n%s", joined)
	}
}

// TestAnalyzeImplMethodSelfReceiverResolves verifies that `self: Self` written
// in an IMPL method resolves to the concrete implementing type, instead of the
// `<invalid>` sentinel (the impl-side counterpart of the protocol's Self binding).
func TestAnalyzeImplMethodSelfReceiverResolves(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "impl_method_self_receiver.elisa", `
struct EventIdAccessor:
    id: int

protocol HasId:
    def get(self: Self) -> int

impl HasId for EventIdAccessor:
    def get(self: Self) -> int:
        return self.id
`)
	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors for impl `self: Self`: %v", result.Errors())
	}
}

// TestAnalyzeImplMethodSelfMatchesConcreteReceiver pins that `self: Self` and the
// repeated concrete receiver type are interchangeable, including a Self-typed
// parameter beyond the receiver.
func TestAnalyzeImplMethodSelfMatchesConcreteReceiver(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "impl_method_self_param.elisa", `
struct Counter:
    n: int

protocol Combinable:
    def combine(self: Self, other: Self) -> int

impl Combinable for Counter:
    def combine(self: Self, other: Self) -> int:
        return self.n + other.n
`)
	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors for impl Self-typed param: %v", result.Errors())
	}
}

func TestAnalyzeBoundTypeParamMethodCallThroughReference(t *testing.T) {
	// Generic protocol-method dispatch must fire when the receiver is a reference to a
	// bound type parameter (`r: mutable R&`), not only a by-value `r: R`. Both forms
	// route through rewriteBoundTypeParamMethodCall, which unwraps the reference before
	// resolving the bound method.
	result := analyzeFunctionAnalysisTestSource(t, "bound_type_param_method_ref.elisa", `
protocol ByteReader:
    def remaining(self: Self) -> u64
    def take(self: mutable Self&, n: u64) -> u64

struct Cursor:
    cursor: mutable u64
    len: u64

impl ByteReader for Cursor:
    def remaining(self: Self) -> u64:
        return self.len - self.cursor
    def take(self: mutable Self&, n: u64) -> u64:
        self.cursor <- self.cursor + n
        return self.cursor

def by_value[R: ByteReader](r: R) -> u64:
    return r.remaining()

def read_two[R: ByteReader](r: mutable R&) -> u64:
    a: u64 = r.remaining()
    r.take(1)
    return a

def main() -> int:
    c: mutable Cursor = Cursor{cursor: 0, len: 4}
    v: u64 = by_value(c)
    n: u64 = read_two(&c)
    return 0
`)
	if len(result.Errors()) != 0 {
		t.Fatalf("unexpected semantic errors for by-ref bound type-param dispatch: %v", result.Errors())
	}
}

func TestDerivedFieldAccessors(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "field_getters.elisa", `
protocol Reading:
    type Amount
    def magnitude(self: Self&) -> Amount
    def valid(self: Self&) -> bool

struct Sample:
    magnitude: i64
    valid: bool

@derive(fields)
impl Reading for Sample:
    type Amount = i64

def check(value: dyn Reading[i64]) -> i32:
    0 if value.valid() and value.magnitude() == 13 else 1

def main() -> i32:
    sample = Sample{magnitude: 13, valid: true}
    check(dyn Reading(&sample))
`)
}

func TestDerivedFieldPassAndInvalidShapes(t *testing.T) {
	const source = `protocol Reading:
    def value(self: Self&) -> i64

struct Sample:
    value: i64

@derive(fields)
impl Reading for Sample:
    pass
`
	analyzeFunctionAnalysisTestSource(t, "derived_pass.elisa", source)
	for _, change := range [][2]string{
		{"value: i64", "other: i64"},
		{"value: i64", "value: bool"},
		{"self: Self&", "self: Self&, scale: i64"},
		{"self: Self&", "self: Self"},
	} {
		invalid := strings.Replace(source, change[0], change[1], 1)
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "invalid_getter.elisa", invalid)
		if !strings.Contains(strings.Join(result.Errors(), "\n"), "@derive(fields)") {
			t.Errorf("expected a derivation error for %q, got %v", change[1], result.Errors())
		}
	}
}

func TestDerivedFieldSameNamedBinding(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "same_named_getter.elisa", `struct Amount:
    units: i64

protocol Reading:
    type Amount
    def magnitude(self: Self&) -> Amount

struct Sample:
    magnitude: Amount

@derive(fields)
impl Reading for Sample:
    type Amount = Amount
`)
}
