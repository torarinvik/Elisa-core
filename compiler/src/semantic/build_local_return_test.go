package semantic

import (
	"strings"
	"testing"
)

// Stage 1 (region-return inference): a function that builds a container in the
// default inferred region (no explicit arena, no `@r`) and RETURNS it is the
// canonical owned-container builder (`def join(...) -> dstr`, `def make() -> darray[T]`).
// It must be accepted: the function is region-polymorphic, the caller threads its
// region in via the hidden `__region_auto` param, and the backend adopts the
// synthesized `__auto_*` region into it (regionPolyAutoAdopts), so the result
// outlives the call.
func TestBuildLocalReturnDarrayIsAccepted(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "build_local_return_darray.elisa", `def collect(n: usize) -> darray[i64]:
    out: mutable darray[i64] = []
    i: mutable usize = 0
    while i < n:
        out.push(i.i64())
        i <- i + 1
    return out
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected no diagnostics for build-local-return darray builder, got:\n%s", strings.Join(errs, "\n"))
	}
}

// A loop expression as the function's tail yields its accumulator: the block it desugars to
// declares the accumulator, so the function builds and returns a local container exactly as
// when the loop's value is bound to a local first.
func TestBuildLocalReturnTailLoopYieldIsAccepted(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "build_local_return_tail_loop.elisa", `def doubled(values: darray[u32]&) -> darray[u32]:
    for position in 0..<values.count |result: mutable darray[u32] = []| -> result:
        result.push(values[position] * 2)
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected no diagnostics for a loop expression yielding its accumulator as the function's value, got:\n%s", strings.Join(errs, "\n"))
	}
}

// The same for an owned string (`dstr` is darray[u8]): a string builder that
// appends bytes into the inferred region and returns it.
func TestBuildLocalReturnDstrIsAccepted(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "build_local_return_dstr.elisa", `def repeat(c: u8, n: usize) -> dstr:
    out: mutable dstr = []
    i: mutable usize = 0
    while i < n:
        out.push(c)
        i <- i + 1
    return out
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected no diagnostics for build-local-return dstr builder, got:\n%s", strings.Join(errs, "\n"))
	}
}

// A GENERIC build-local-return builder is now accepted: region-poly `__region_auto` threading
// composes with generic specialization (specializeFuncType carries RegionPolymorphic; the instance
// threads + adopts the caller region). Runtime soundness across specializations is covered under
// ASan in TestBuildLocalReturnGenericAdoptedNoUAF.
func TestGenericBuildLocalReturnAccepted(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "build_local_return_generic.elisa", `def make_gen[T](n: usize, seed: T) -> darray[T]:
    out: mutable darray[T] = []
    _ = out.resize(n)
    i: mutable usize = 0
    while i < n:
        out[i] <- seed
        i <- i + 1
    return out
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a generic build-local-return builder to be accepted, got:\n%s", strings.Join(errs, "\n"))
	}
}

// SOUNDNESS FLOOR: the build-local-return relaxation must NOT leak to the
// store-into-longer-lived-storage path. Building in the inferred region and
// storing into a caller field is a use-after-free unless the function's
// ambient region is bound to that field's caller region. With a second
// reference parameter there is no unique target to bind it to, so the store
// stays rejected.
func TestBuildLocalStoreIntoFieldStillRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "build_local_store_field.elisa", `struct Cache:
    items: mutable darray[i64]

def fill(self: mutable Cache&, other: mutable Cache&, n: usize) -> void:
    out: mutable darray[i64] = []
    i: mutable usize = 0
    while i < n:
        out.push(i.i64())
        i <- i + 1
    self.items <- out
`)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, "escapes") || !strings.Contains(joined, "store into longer-lived storage") {
		t.Fatalf("expected escape error for storing an inferred-region collection into a caller field, got:\n%s", joined)
	}
}

// The single-target rehash shape (`self.items <- out` with `self` the only reference param)
// is accepted because the store is made sound: `self` gets an inferred region and the
// function's ambient allocation region is bound to it, so `out` is built directly in the
// caller's arena (runtime-verified by TestStructFieldReplacedByFreshLocalSurvivesCall).
func TestBuildLocalStoreIntoSoleRefParamFieldThreadsRegion(t *testing.T) {
	file, result := parseAndAnalyzeOptimizationFactsTest(t, "build_local_store_sole_field.elisa", `struct Cache:
    items: mutable darray[i64]

def fill(self: mutable Cache&, n: usize) -> void:
    out: mutable darray[i64] = []
    i: mutable usize = 0
    while i < n:
        out.push(i.i64())
        i <- i + 1
    self.items <- out
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected the sole-target field replacement to be accepted, got:\n%s", strings.Join(errs, "\n"))
	}
	fn := testFuncDeclByName(t, file, "fill")
	if fn.AmbientGrownContainerRegion != "__rg_self" {
		t.Fatalf("expected fill's ambient region to be bound to __rg_self, got %q", fn.AmbientGrownContainerRegion)
	}
}

// SOUNDNESS: a region-polymorphic call's result is allocated in the caller's ambient region even
// though its return type is region-less (the region rides the threaded arena, not the type). When
// such a result — a darray, OR a struct that transitively holds region-allocated data — is stored
// through a mutable ref parameter (or any storage that outlives the function's region), it dangles
// once that region is freed. This was a silent use-after-free; it must now be rejected.
// With a SINGLE mutable target the factory result is built in that target's region (the ambient
// region adopts it), and a call stored DIRECTLY into a struct-ref place is built in that place's
// region (destination-driven allocation). Binding the result to a local first puts it in the
// ambient region; with a second mutable target that region cannot be adopted, so the store must
// still be rejected.
func TestRegionPolyResultStoredThroughRefParamRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "rp_store_escape.elisa", `struct Holder:
    items: mutable darray[i64]
def make_items() -> darray[i64]:
    out: mutable darray[i64] = []
    out.push(7)
    return out
def store_into(dst: mutable Holder&, other: mutable Holder&) -> void:
    items: darray[i64] = make_items()
    dst.items <- items
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "escapes its inferred region") {
		t.Fatalf("storing a region-poly result through a ref param must be rejected as an escape, got:\n%s", all)
	}
}

// A region-poly result holding region data in a STRUCT (the UserSettings_Load shape) is the same
// dangling store — the struct type carries no region but its darray field lives in the auto region.
func TestRegionPolyStructResultStoredThroughRefParamRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "rp_struct_store_escape.elisa", `struct Users:
    user: mutable darray[i64]
struct Mgr:
    users: mutable Users
def make_users() -> Users:
    return Users{user: [1, 2, 3]}
def bad_store(dst: mutable Mgr&, other: mutable Mgr&) -> void:
    users: Users = make_users()
    dst.users <- users
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "escapes its inferred region") {
		t.Fatalf("storing a region-poly STRUCT result through a ref param must be rejected, got:\n%s", all)
	}
}

// Must NOT over-fire: returning a region-poly result (the caller adopts its region) and binding it
// to a local that does not outlive the region are both legitimate and must still compile.
func TestRegionPolyResultReturnAndLocalBindStillAccepted(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "rp_store_ok.elisa", `struct Users:
    user: mutable darray[i64]
def make_users() -> Users:
    return Users{user: [1, 2, 3]}
def forward() -> Users:
    return make_users()
def use_local() -> i64:
    u: Users = make_users()
    return u.user[0]
`)
}

// The same region-poly-result dangle through the in-place container mutations (push / dict.put),
// not just assignment: pushing/putting a region-poly result into a container whose storage
// outlives the function dangles once the ambient region frees. Both must be rejected.
// With a single mutable container param the void grower's ambient region is bound to it and
// the region-poly result is built in the caller's arena (accepted; runtime-verified by
// TestVoidGrowerRegionPolyResultPushRuns). With a second mutable container there is no single
// target to bind, so the push still escapes.
func TestRegionPolyResultPushedIntoRefParamContainerRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "rp_push_escape.elisa", `def make_item() -> darray[i64]:
    out: mutable darray[i64] = []
    out.push(7)
    return out
def fill(dst: mutable darray[darray[i64]]&, other: mutable darray[darray[i64]]&) -> void:
    dst.push(make_item())
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "escapes its inferred region") {
		t.Fatalf("pushing a region-poly result into a ref-param container must be rejected, got:\n%s", all)
	}
}

func TestRegionPolyResultPutIntoRefParamDictRejected(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "rp_put_escape.elisa", `def make_item() -> darray[i64]:
    out: mutable darray[i64] = []
    out.push(7)
    return out
def fill(dst: mutable dict[cstr, darray[i64]]&, other: mutable dict[cstr, darray[i64]]&) -> void:
    _ = dst.put("k", make_item())
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "escapes its inferred region") {
		t.Fatalf("putting a region-poly result into a ref-param dict must be rejected, got:\n%s", all)
	}
}

func TestReturnedStructWithRebuiltFieldUsesCallerRegion(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "rebuilt_field.elisa", `error Failure:
    Empty

struct Buffer:
    data: mutable darray[u8]

def add(bytes: mutable darray[u8], byte: u8) -> darray[u8] can[Memory.Allocate, Abort.Panic]:
    bytes.push(byte)
    bytes

def rebuilt(buffer: mutable Buffer, count: usize) -> Buffer error[Failure] can[Memory.Allocate, Abort.Panic]:
    raise Failure.Empty if count == 0
    buffer.data <-
        for index in 0..<count |bytes: mutable darray[u8] = add([], 42).add(43)| -> bytes:
            bytes.push(index.u8())
    buffer

def unchanged(buffer: Buffer) -> Buffer error[Failure]:
    buffer
`)
	if !regionPolymorphicFuncType(t, result, "rebuilt").RegionPolymorphic {
		t.Fatal("the returned buffer must keep its rebuilt field alive")
	}
	if regionPolymorphicFuncType(t, result, "unchanged").RegionPolymorphic {
		t.Fatal("a forwarded buffer needs no new arena")
	}
}

// A struct local whose array fields start at their defaults grows in the function's own
// region. Returned inside a tuple it must be built in the caller's region, as it is when
// returned alone; a function that returns only a number from it keeps its own region.
func TestDefaultedStructLocalReturnedInTupleUsesCallerRegion(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "defaulted_struct_in_tuple.elisa", `struct Columns:
    pool: mutable darray[i64] = []

def grow(capacity: usize, columns: mutable Columns&) -> i64 can[Memory.Allocate, Abort.Panic]:
    columns.pool.resize(capacity)
    capacity.i64()

def grown_here(capacity: usize) -> (size: i64, columns: Columns) can[Memory.Allocate, Abort.Panic]:
    columns: mutable Columns = Columns{}
    columns.pool.resize(capacity)
    (capacity.i64(), columns)

def grown_by_callee(capacity: usize) -> (size: i64, columns: Columns) can[Memory.Allocate, Abort.Panic]:
    columns: mutable Columns = Columns{}
    size: i64 = grow(capacity, &columns)
    (size, columns)

def measured(capacity: usize) -> i64 can[Memory.Allocate, Abort.Panic]:
    columns: mutable Columns = Columns{}
    grow(capacity, &columns)
`)
	for _, name := range []string{"grown_here", "grown_by_callee"} {
		if !regionPolymorphicFuncType(t, result, name).RegionPolymorphic {
			t.Fatalf("%s returns columns that must outlive its own region", name)
		}
	}
	if regionPolymorphicFuncType(t, result, "measured").RegionPolymorphic {
		t.Fatal("a function that returns only a number needs no caller region")
	}
}

// The same holds when the struct and the function are declared inside a module.
func TestDefaultedModuleStructLocalReturnedInTupleUsesCallerRegion(t *testing.T) {
	result := analyzeFunctionAnalysisTestSource(t, "defaulted_module_struct_in_tuple.elisa", `module Joined:
    public:
        struct Columns:
            pool: mutable darray[i64] = []

        def grown(capacity: usize) -> (size: i64, columns: Columns) can[Memory.Allocate, Abort.Panic]:
            columns: mutable Columns = Columns{}
            columns.pool.resize(capacity)
            (capacity.i64(), columns)
`)
	found := false
	for name, member := range result.GlobalScope.Symbols {
		if fnType, isFunc := member.Type.(*FuncType); isFunc && strings.HasSuffix(name, "grown") {
			found = true
			if !fnType.RegionPolymorphic {
				t.Fatalf("%s returns columns that must outlive its own region", name)
			}
		}
	}
	if !found {
		t.Fatal("function grown not found")
	}
}
