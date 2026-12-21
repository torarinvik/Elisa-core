package semantic

import (
	"strings"
	"testing"

	"elisacore/src/ast"
)

// docs/91 S4: growing a container that is a FIELD of a region-param struct ref param
// (`def fill[@r](m: mutable Mod& @r): m.bits.push(..)`). The struct's region is propagated onto the
// field type so the growth-site gate resolves it; the backend threads the caller's region. These
// tests lock in the SAFE surface: pure growth accepted, every borrow-OUT of the grown field that
// loses the region tie rejected, and the explicit `@r` return accepted (the sound escape hatch).

const s4Hdr = "struct Mod[@owner]:\n    bits: mutable darray[u8]\n"

func s4analyze(t *testing.T, name, body string) string {
	t.Helper()
	res := analyzeTreeTestSourceWithSemanticErrors(t, name+".elisa", s4Hdr+body)
	return strings.Join(res.Errors(), " | ")
}

// Pure field growth via a region-param struct ref param is accepted (the S4 enablement).
func TestS4FieldGrowthAccepted(t *testing.T) {
	errs := s4analyze(t, "s4_growth", `def fill[@r](m: mutable Mod& @r) -> i64:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return i64(m.bits[0])
`)
	if errs != "" {
		t.Fatalf("field growth on a region-param struct ref must be accepted, got: %s", errs)
	}
}

// A scalar field set from a scalar-returning call builds no container: the param needs no
// region, so a plain local can be passed without one.
func TestScalarFieldFromCallInfersNoRegion(t *testing.T) {
	source := `struct Q:
    head: mutable usize

def idx(q: Q&) -> usize:
    return q.head + 1

def bump(q: mutable Q&) -> void:
    q.head <- idx(q)

def main() -> i64:
    q: mutable Q = Q{head: 0}
    bump(&q)
    return q.head.i64()
`
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "scalar_field_from_call.elisa", source).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("a scalar field store must not infer a region parameter, got: %s", joined)
	}
}

func TestNestedMutableScratchFieldThreadsInferredRegion(t *testing.T) {
	source := `struct Scratch:
    values: mutable darray[usize]

struct Workspace:
    scratch: mutable Scratch

def prepare(scratch: mutable Scratch&) -> void can[Memory.Allocate, Abort.Panic]:
    scratch.values.push(1)

def verify(workspace: mutable Workspace&) -> void can[Memory.Allocate, Abort.Panic]:
    prepare(&workspace.scratch)
`
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "nested_mutable_scratch_region.elisa", source).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("nested mutable scratch field must carry its inferred storage region, got: %s", joined)
	}
}

// Returning a VIEW into the grown field with a region-LESS return type loses the @r tie → reject
// (this was a confirmed use-after-free before the escape coverage was added).
func TestS4ReturnViewRegionlessRejected(t *testing.T) {
	errs := s4analyze(t, "s4_ret_view", `def leak[@r](m: mutable Mod& @r) -> view[u8]:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return m.bits[0:1]
`)
	if !strings.Contains(errs, "region parameter") {
		t.Fatalf("returning a region-less view into a grown @r field must be rejected, got: %s", errs)
	}
}

// Returning the grown darray field itself region-less likewise loses the tie → reject.
func TestS4ReturnDarrayRegionlessRejected(t *testing.T) {
	errs := s4analyze(t, "s4_ret_darray", `def leak[@r](m: mutable Mod& @r) -> darray[u8]:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return m.bits
`)
	if !strings.Contains(errs, "region parameter") {
		t.Fatalf("returning a region-less darray of a grown @r field must be rejected, got: %s", errs)
	}
}

// The sound escape hatch: an explicit `@r` return is ACCEPTED at the definition (the caller-side
// escape check then catches a caller that stores it past the region, and allows in-lifetime use).
func TestS4ReturnViewAtRAccepted(t *testing.T) {
	errs := s4analyze(t, "s4_ret_at_r", `def view_of[@r](m: mutable Mod& @r) -> view[u8] @r:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return m.bits[0:1]
`)
	if errs != "" {
		t.Fatalf("explicit `-> view[u8] @r` return must be accepted (sound, caller-checked), got: %s", errs)
	}
}

// Caller storing an explicit-@r returned view PAST the region's death is rejected (the borrow-out is
// caught at the call site).
func TestS4ExplicitReturnViewEscapeCaughtAtCaller(t *testing.T) {
	errs := s4analyze(t, "s4_caller_escape", `def view_of[@r](m: mutable Mod& @r) -> view[u8] @r:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return m.bits[0:1]

def caller() -> i64:
    can Abort.Panic:
        escaped: mutable view[u8] = zeroed
        region inner(64):
            m: mutable Mod& @inner = new[inner] Mod(bits: [])
            escaped <- view_of(m)
        return i64(escaped[0])
`)
	if !strings.Contains(errs, "outlives") && !strings.Contains(errs, "dangling") {
		t.Fatalf("storing an @r-returned view past the region must be rejected at the caller, got: %s", errs)
	}
}

// S4 Stage 1: ZERO-annotation inference. `def fill(m: mutable Mod&): m.bits.push(..)` over a plain
// (region-param-less) struct is rewritten in place into the `[@r]`/`Mod& @r` form — the caller's
// region threads to the field growth automatically, no annotation required.
func TestS4Stage1ZeroAnnotationGrowthInferred(t *testing.T) {
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "s4s1_growth.elisa",
		"struct Mod:\n    bits: mutable darray[u8]\n"+`def fill(m: mutable Mod&) -> i64:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return i64(m.bits[0])
`).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("zero-annotation struct-field growth must be accepted (region inferred), got: %s", joined)
	}
}

// An unrelated explicit lifetime must not suppress inference for another mutable struct
// reference whose container field is grown. The two region parameters describe independent
// owners: `input` is borrowed from the caller, while `mod.bits` is backed by the local Mod.
func TestExplicitRegionParamDoesNotSuppressIndependentFieldGrowth(t *testing.T) {
	source := "struct Mod:\n    bits: mutable darray[i64]\n" + `def fill[@input](input: darray[i64]& @input, mod: mutable Mod&) -> void:
    can Memory.Allocate, Abort.Panic:
        mod.bits.push(input.count.i64())

def caller[@input](input: darray[i64]& @input) -> i64:
    can Memory.Allocate, Abort.Panic:
        mod: mutable Mod = Mod{bits: []}
        fill(input, mod)
        return 0
`
	errs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "explicit_region_independent_growth.elisa", source).Errors(), " | ")
	if errs != "" {
		t.Fatalf("an explicit input lifetime must not suppress the independent struct-field growth lifetime, got: %s", errs)
	}

	unsafeSource := source + `
def leak[@input](input: darray[i64]& @input, mod: mutable Mod&) -> view[i64]:
    can Memory.Allocate, Abort.Panic:
        mod.bits.push(input.count.i64())
        return mod.bits[0:1]
`
	unsafeErrs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "explicit_region_independent_growth_escape.elisa", unsafeSource).Errors(), " | ")
	if !strings.Contains(unsafeErrs, "region parameter") || strings.Contains(unsafeErrs, "no region to grow into") {
		t.Fatalf("independent region inference must retain the region-less return escape rejection, got: %s", unsafeErrs)
	}
}

// A struct parameter must acquire a region when one of its fields is forwarded to a callee that
// grows it. This is the indirect form of `param.field.push(..)`: the caller-owned field region
// still has to cross each function boundary, and a borrow of that field must remain escape-checked.
func TestStructFieldForwardingToRegionRequiringCallee(t *testing.T) {
	source := "struct Workspace:\n    nodes: mutable darray[i64]\n    children: mutable darray[i64]\n" + `def append_both(nodes: mutable darray[i64]&, children: mutable darray[i64]&) -> void:
    can Memory.Allocate, Abort.Panic:
        nodes.push(1)
        children.push(2)

def append_tied[@r](nodes: mutable darray[i64]& @r, children: mutable darray[i64]& @r) -> void:
    can Memory.Allocate, Abort.Panic:
        nodes.push(3)
        children.push(4)

def forward(workspace: mutable Workspace&) -> void:
    can Memory.Allocate, Abort.Panic:
        append_both(&workspace.nodes, &workspace.children)
        append_tied(&workspace.nodes, &workspace.children)

def caller() -> i64:
    can Memory.Allocate, Abort.Panic:
        workspace: mutable Workspace = Workspace{nodes: [], children: []}
        forward(workspace)
        return 0
`
	errs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "struct_field_forward_region.elisa", source).Errors(), " | ")
	if errs != "" {
		t.Fatalf("forwarding struct fields into region-requiring callees must thread the containing struct's region, got: %s", errs)
	}

	unsafeSource := source + `def leak(workspace: mutable Workspace&) -> view[i64]:
    can Memory.Allocate, Abort.Panic:
        append_both(&workspace.nodes, &workspace.children)
        return workspace.nodes[0:1]
`
	unsafeErrs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "struct_field_forward_region_escape.elisa", unsafeSource).Errors(), " | ")
	if !strings.Contains(unsafeErrs, "region parameter") {
		t.Fatalf("forwarding must not permit a region-less borrow of the field to escape, got: %s", unsafeErrs)
	}
}

// A hand-written region parameter for one input must not disable inference for an unrelated
// struct field that the function grows. The two region lifetimes are independent and both must
// be threaded through the function boundary.
func TestExplicitRegionParameterComposesWithInferredStructRegion(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "explicit_plus_inferred_region.elisa", `struct Scratch:
    values: mutable darray[u8]

def route[@source](source: darray[u8]& @source, scratch: mutable Scratch&) -> void:
    can Memory.Allocate, Abort.Panic:
        scratch.values.push(source[0])

def caller[@source, @scratch](source: darray[u8]& @source, scratch: mutable Scratch& @scratch) -> void:
    can Memory.Allocate, Abort.Panic:
        route(source, scratch)
	`)
	if joined := strings.Join(result.Errors(), " | "); joined != "" {
		t.Fatalf("explicit and inferred region parameters must compose independently, got: %s", joined)
	}
	routeSymbol, ok := result.GlobalScope.Lookup("route")
	if !ok || routeSymbol == nil {
		t.Fatal("route declaration was not added to the global scope")
	}
	route, ok := routeSymbol.Node.(*ast.FuncDecl)
	if !ok {
		t.Fatalf("route declaration has node type %T", routeSymbol.Node)
	}
	if len(route.RegionParams) != 2 || route.RegionParams[0] != "source" || route.RegionParams[1] != "__rg_scratch" {
		t.Fatalf("expected independent explicit and inferred regions, got %v", route.RegionParams)
	}
}

func TestExplicitRegionParameterComposesWithForwardedStructRegion(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "explicit_plus_forwarded_region.elisa", `struct Scratch:
    values: mutable darray[u8]

def append_into[@owner](scratch: mutable Scratch& @owner, value: u8) -> void:
    can Memory.Allocate, Abort.Panic:
        scratch.values.push(value)

def forward[@source](source: darray[u8]& @source, scratch: mutable Scratch&) -> void:
    can Memory.Allocate, Abort.Panic:
        append_into(scratch, source[0])

def caller[@source, @target](source: darray[u8]& @source, scratch: mutable Scratch& @target) -> void:
    can Memory.Allocate, Abort.Panic:
        forward(source, scratch)
`)
	if joined := strings.Join(result.Errors(), " | "); joined != "" {
		t.Fatalf("an explicit region must compose with a forwarded inferred struct region, got: %s", joined)
	}
	forwardSymbol, ok := result.GlobalScope.Lookup("forward")
	if !ok || forwardSymbol == nil {
		t.Fatal("forward declaration was not added to the global scope")
	}
	forward, ok := forwardSymbol.Node.(*ast.FuncDecl)
	if !ok {
		t.Fatalf("forward declaration has node type %T", forwardSymbol.Node)
	}
	if len(forward.RegionParams) != 2 || forward.RegionParams[0] != "source" || forward.RegionParams[1] != "__rg_scratch" {
		t.Fatalf("expected explicit and forwarded regions to remain independent, got %v", forward.RegionParams)
	}
}

// Forwarding a growable field through a helper must infer the enclosing struct's region just like
// growing that field directly. Otherwise the callee's hidden region argument cannot be derived from
// `&workspace.values`, although the caller owns the lifetime-bearing struct reference.
func TestRegionPolyProjectedStructFieldForwardingInferred(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "projected_struct_field_forward.elisa", `struct Workspace:
    values: mutable darray[i64]

def append_one(values: mutable darray[i64]&, value: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        values.push(value)

def append_from_member(workspace: mutable Workspace&) -> void:
    can Memory.Allocate, Abort.Panic:
        append_one(&workspace.values, 1)

def append_with_other_region[@r](values: mutable darray[i64]& @r, workspace: mutable Workspace&) -> void:
    can Memory.Allocate, Abort.Panic:
        append_one(&workspace.values, 2)
        values.push(3)

def caller[@r](workspace: mutable Workspace& @r) -> void:
    can Memory.Allocate, Abort.Panic:
        append_from_member(workspace)

def caller_with_distinct_regions[@values, @workspace](values: mutable darray[i64]& @values, workspace: mutable Workspace& @workspace) -> void:
    can Memory.Allocate, Abort.Panic:
        append_with_other_region(values, workspace)
`)
	if joined := strings.Join(result.Errors(), " | "); joined != "" {
		t.Fatalf("forwarding a mutable container field must infer its enclosing region, got: %s", joined)
	}
	symbol, ok := result.GlobalScope.Lookup("append_from_member")
	if !ok || symbol == nil {
		t.Fatal("append_from_member declaration was not added to the global scope")
	}
	fn, ok := symbol.Node.(*ast.FuncDecl)
	if !ok {
		t.Fatalf("append_from_member declaration has node type %T", symbol.Node)
	}
	if len(fn.RegionParams) != 1 || fn.RegionParams[0] != "__rg_workspace" {
		t.Fatalf("expected the struct parameter's inferred region, got %v", fn.RegionParams)
	}
	otherSymbol, ok := result.GlobalScope.Lookup("append_with_other_region")
	if !ok || otherSymbol == nil {
		t.Fatal("append_with_other_region declaration was not added to the global scope")
	}
	otherFn, ok := otherSymbol.Node.(*ast.FuncDecl)
	if !ok {
		t.Fatalf("append_with_other_region declaration has node type %T", otherSymbol.Node)
	}
	if len(otherFn.RegionParams) != 2 || otherFn.RegionParams[0] != "r" || otherFn.RegionParams[1] != "__rg_workspace" {
		t.Fatalf("expected explicit and projected-field regions to remain independent, got %v", otherFn.RegionParams)
	}
}

// Nested projected fields must preserve the local outer struct's ambient region when a
// scratch container is forwarded to a region-requiring helper. This is the shape used by
// proof-side reusable validation workspaces; rejecting it forces sound callers to allocate
// a fresh workspace for every proposition.
func TestRegionPolyNestedLocalStructFieldForwardingInferred(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "nested_local_struct_field_forward.elisa", `struct Scratch:
    values: mutable darray[i64]

struct Workspace:
    scratch: Scratch

def append_one(values: mutable darray[i64]&) -> void:
    can Memory.Allocate, Abort.Panic:
        values.push(1)

def forward(workspace: mutable Workspace&) -> void:
    can Memory.Allocate, Abort.Panic:
        append_one(&workspace.scratch.values)

def caller() -> i64:
    can Memory.Allocate, Abort.Panic:
        workspace: mutable Workspace = Workspace{scratch: Scratch{values: []}}
        forward(workspace)
        return workspace.scratch.values.count.i64()
`)
	if joined := strings.Join(result.Errors(), " | "); joined != "" {
		t.Fatalf("nested local struct field forwarding must infer the enclosing region, got: %s", joined)
	}
}

// Stage 1 must NOT widen the safe surface: the inferred region param drives the SAME borrow-out
// escape check as the explicit form, so a region-less view return over the inferred param is still
// rejected (was a use-after-free; the escape coverage is independent of how the region arrived).
func TestS4Stage1InferredReturnViewRegionlessRejected(t *testing.T) {
	errs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "s4s1_leak.elisa",
		"struct Mod:\n    bits: mutable darray[u8]\n"+`def leak(m: mutable Mod&) -> view[u8]:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return m.bits[0:1]
`).Errors(), " | ")
	if !strings.Contains(errs, "region parameter") {
		t.Fatalf("region-less view return over an INFERRED region param must be rejected, got: %s", errs)
	}
}

// Returning a REF into the grown field with a region-less type also loses the @r tie (was a confirmed
// use-after-free via `&m.bits[0]`) → reject. The check peels &/index/field to the borrowed region.
func TestS4ReturnRefRegionlessRejected(t *testing.T) {
	errs := s4analyze(t, "s4_ret_ref", `def leak[@r](m: mutable Mod& @r) -> u8&:
    can Memory.Allocate, Abort.Panic:
        m.bits.push(65)
        return &m.bits[0]
`)
	if !strings.Contains(errs, "region parameter") {
		t.Fatalf("returning a region-less ref into a grown @r field must be rejected, got: %s", errs)
	}
}

// Region-poly forwarding inference: a wrapper that forwards a region-less container ref param to a
// callee requiring a region there is itself made region-poly (no "cannot infer region parameter").
func TestRegionPolyForwardingInferred(t *testing.T) {
	errs := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "fwd.elisa", `struct Mod:
    bits: mutable darray[u8]
def sink(dst: mutable darray[Mod]&, v: Mod) -> void:
    can Memory.Allocate, Abort.Panic:
        dst.push(v)
def mid(dst: mutable darray[Mod]&, v: Mod) -> void:
    can Memory.Allocate, Abort.Panic:
        sink(dst, v)
`).Errors(), " | ")
	if errs != "" {
		t.Fatalf("forwarding a container ref param to a region-requiring callee must infer region-poly, got: %s", errs)
	}
}

const recordBorrowSource = `struct Rows:
    items: darray[i64]

def fields[@r](rows: Rows& @r) -> view[i64] @r:
    rows.items[:]

def count(rows: Rows&) -> i64:
    fields(rows).len.i64()

`

func TestReadOnlyRecordParameterBorrow(t *testing.T) {
	const source = recordBorrowSource + `def forward(rows: Rows) -> i64:
    count(rows)

def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    rows: Rows = Rows{items: [1, 2]}
    0 if forward(rows) == 2 else 1`
	for _, arg := range []string{"rows", "&rows"} {
		analyzeTreeTestSource(t, "borrow_record.elisa", strings.Replace(source, "count(rows)", "count("+arg+")", 1))
	}
	analyzeTreeTestSource(t, "owned_result.elisa", recordBorrowSource+`def forward(rows: Rows) -> darray[i64] can[Memory.Allocate, Abort.Panic]:
    [count(rows), count(&rows)]

def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    rows: Rows = Rows{items: [1, 2]}
    sizes = forward(rows) can[Memory.Allocate, Abort.Panic]
    0 if sizes[0] == 2 and sizes[1] == 2 else 1`)
}

func TestReadOnlyRecordParameterBorrowRejectsEscape(t *testing.T) {
	for name, body := range map[string]string{
		"return": `def loan(rows: Rows&) -> view[i64]:
    fields(rows)
def escape(rows: Rows) -> view[i64]:
    loan(rows)`,
		"output": `def keep(rows: Rows&, out: mutable view[i64]&) -> void:
    out <- fields(rows)
def leak(rows: Rows, out: mutable view[i64]&) -> void:
    keep(rows, out)`,
		"write": `def grow(rows: mutable Rows&) -> void can[Memory.Allocate, Abort.Panic]:
    rows.items.push(1) can[Memory.Allocate, Abort.Panic]
def forward(rows: Rows) -> void can[Memory.Allocate, Abort.Panic]:
    grow(rows) can[Memory.Allocate, Abort.Panic]`,
	} {
		source := recordBorrowSource + body
		if name == "write" {
			source = strings.Replace(source, "items: darray", "items: mutable darray", 1)
		}
		errors := analyzeTreeTestSourceWithSemanticErrors(t, name+".elisa", source).Errors()
		if !mentionsUninferredRegion(strings.Join(errors, "\n")) {
			t.Errorf("%s: expected rejected borrow, got %v", name, errors)
		}
	}
}

func TestCallScopedRecordLiteral(t *testing.T) {
	analyzeTreeTestSource(t, "record_literal.elisa", `struct Pair:
    left: i64
    right: i64

def sum(pair: Pair&) -> i64:
    pair.left + pair.right

def use(value: i64) -> i64:
    sum(Pair{left: value, right: 4})

def write(pair: Pair&, values: mutable view[i64]) -> void can[Abort.Panic]:
    values[0] <- pair.left

def scalar_output(values: mutable view[i64]) -> void can[Abort.Panic]:
    write(Pair{left: 1, right: 2}, values) can Abort.Panic
`)
}

func TestCallScopedRecordLiteralRefusesEscape(t *testing.T) {
	for name, body := range map[string]string{
		"external": `extern read_pair(pair: Pair&) -> i64
def use() -> i64:
    read_pair(Pair{left: 1})`,
		"global": `def read_pair(pair: Pair&) -> i64 can[Global.Write]:
    pair.left
def use() -> i64 can[Global.Write]:
    read_pair(Pair{left: 1}) can Global.Write`,
		"mutable": `def change(pair: mutable Pair&) -> void:
    pair.left <- 3
def use() -> void:
    change(Pair{left: 1})`,
		"return": `def identity(pair: Pair&) -> Pair&:
    pair
def use() -> Pair&:
    identity(Pair{left: 1})`,
		"callback": `def use(read: fn(Pair&) -> i64) -> i64:
    read(Pair{left: 1})`,
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, name+".elisa", "struct Pair:\n    left: mutable i64\n\n"+body+"\n")
			if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "expects") || !strings.Contains(errors, "Pair&") {
				t.Fatalf("expected rejected temporary borrow, got %s", errors)
			}
		})
	}
}

func TestNoAddressOfRecordLiteral(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "address.elisa", `struct Pair:
    left: i64

def escape() -> Pair&:
    &Pair{left: 1}
`)
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "cannot take the address of a record literal") {
		t.Fatal(errors)
	}
}

func TestCallScopedRecordResult(t *testing.T) {
	const source = `struct Row:
    value: i64

def make_row(x: i64) -> Row:
    Row{value: x}

def read_row(row: Row&) -> i64:
    row.value

def use() -> i64:
    read_row((make_row(1)))
`
	result := analyzeTreeTestSource(t, "result.elisa", source)
	if errors := Analyze(result.File).Errors(); len(errors) != 0 {
		t.Fatalf("rechecking the call treated the implicit borrow as an explicit address: %v", errors)
	}
	for name, bad := range map[string]string{
		"address": "def loan() -> Row&:\n    &make_row(1)",
		"mutable": "def update(row: mutable Row&) -> i64:\n    row.value\ndef invalid() -> i64:\n    update(make_row(1))",
		"return":  "def borrow(row: Row&) -> Row&:\n    row\ndef invalid() -> Row&:\n    borrow(make_row(1))",
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, name+".elisa", source+"\n"+bad+"\n")
			expected := "expects"
			if name == "address" {
				expected = "cannot take the address"
			}
			if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, expected) {
				t.Fatalf("expected %s, got %s", expected, errors)
			}
		})
	}
}

func TestCallScopedScalarViews(t *testing.T) {
	const source = `struct Rows:
    values: mutable view[i64]

def pack(values: mutable view[i64]) -> Rows:
    Rows{values: values}

def update(rows: Rows&) -> void can[Abort.Panic]:
    rows.values[0] <- 42

def run(values: mutable view[i64]) -> void can[Abort.Panic]:
    update(pack(values)) can Abort.Panic
`
	analyzeTreeTestSource(t, "view_header.elisa", source)
	for replacement, diagnostic := range map[string]string{
		"mutable values: mutable view[i64]": "expects Rows&",
		"mutable values: view[i64]":         "cannot assign to read-only view",
	} {
		bad := strings.Replace(source, "    values: mutable view[i64]", "    "+replacement, 1)
		result := analyzeTreeTestSourceWithSemanticErrors(t, "rebind.elisa", bad)
		if errs := strings.Join(result.Errors(), "\n"); !strings.Contains(errs, diagnostic) {
			t.Fatalf("expected %s, got %s", diagnostic, errs)
		}
	}
	references := &ViewType{Mutable: true, Elem: &RefType{Elem: &BuiltinType{Name: "i64"}}}
	holder := &StructType{Fields: map[string]Field{"values": {Type: references}}}
	if scalarViewOutput(&RefType{Elem: holder}) {
		t.Fatal("view of references can retain the temporary")
	}
}
