package semantic

import (
	"fmt"
	"strings"
	"testing"
)

// A global's owning container returned by value shares the global's buffer with the caller;
// the global's next growth frees it under the caller's copy (verified by running: the copy
// read the global's later write).
func TestAnalyzeRejectsReturningGlobalStorageByValue(t *testing.T) {
	cases := map[string]string{
		"global_field.neg.elisa": `struct Box:
    items: mutable darray[i64]

global store: mutable Box

def items_of() -> darray[i64]:
    return store.items
`,
		"global_bare.neg.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]:
    return gitems
`,
		"global_nested_paren.neg.elisa": `struct Inner:
    items: mutable darray[i64]

struct Outer:
    inner: mutable Inner

global store: mutable Outer

def items_of() -> darray[i64]:
    return (store.inner.items)
`,
		"global_tail.neg.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]:
    gitems
`,
		"global_via_local.neg.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]:
    x: darray[i64] = gitems
    return x
`,
		"global_via_assign.neg.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]:
    x: mutable darray[i64] = []
    x <- gitems
    return x
`,
		"global_dstr.neg.elisa": `global mutable name: mutable dstr = zeroed

def name_of() -> dstr:
    return name
`,
		"global_struct_holder.neg.elisa": `struct Box:
    items: mutable darray[i64]

global store: mutable Box

def box_of() -> Box:
    return store
`,
	}
	for name, source := range cases {
		result := analyzeTreeTestSourceWithSemanticErrors(t, name, source)
		all := strings.Join(result.Errors(), "\n")
		if !strings.Contains(all, "cannot be returned by value with a region-less type (the copy shares the global's storage") {
			t.Fatalf("%s: expected global-storage return rejection, got:\n%s", name, all)
		}
	}
}

func TestAnalyzeAcceptsGlobalStorageReturnsThatDoNotShare(t *testing.T) {
	cases := map[string]string{
		"global_ref.pos.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]&:
    can Global.Read:
        return &gitems
`,
		"global_scalar.pos.elisa": `struct Box:
    items: mutable darray[i64]
    n: i64

global store: mutable Box

def first() -> i64:
    can Global.Read:
        return store.items[0] + store.n

def count() -> i64:
    can Global.Read:
        return store.items.count.i64()
`,
		"global_fresh.pos.elisa": `global mutable gitems: mutable darray[i64] = zeroed

def items_of() -> darray[i64]:
    can Global.Read:
        out: mutable darray[i64] = []
        out.extend([v for v in gitems])
        return out
`,
	}
	for name, source := range cases {
		analyzeTreeTestSource(t, name, source)
	}
}

func TestBorrowedViewGlobalRetentionAcrossCalls(t *testing.T) {
	const source = `
global mutable saved: view[u8]? = null
global mutable length: i64 = 0

def retain(input: view[u8]) -> void can[Global.Write]:
    alias = input
    can Global.Write:
        saved <- alias

def forward(callback: fn(view[u8]) -> void can[Global.Write], input: view[u8]) -> void can[Global.Write]:
    callback(input) can Global.Write

def measure(input: view[u8]) -> void can[Global.Write]:
    can Global.Write:
        length <- input.len

def call() -> void can[Global.Write]:
    local: u8[1] = [42]
    `
	for _, call := range []string{"retain(local[0:1])", "forward(retain, local[0:1])"} {
		t.Run(call, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "retained_view.elisa", source+call+" can Global.Write\n")
			if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "call may retain a reference to function-local storage in a global") {
				t.Fatalf("expected global retention diagnostic, got:\n%s", all)
			}
		})
	}
	analyzeTreeTestSource(t, "measured_view.elisa", source+"measure(local[0:1]) can Global.Write\n")
}

// A field of a global is typed by the global's declaration: copying bytes into its byte
// array and pushing a scalar keep nothing of the caller's storage, while pushing the view
// itself does.
func TestGlobalContainerFieldRetentionFollowsElementType(t *testing.T) {
	const source = `
extern open_library(path: cstr, mode: i32) -> void&?

struct Table:
    names: mutable darray[%s]
    handles: mutable darray[u64]

global mutable table: Table = zeroed

def opened(path: cstr) -> void&? can[Abort.Panic, Memory.Allocate, Global.Read, Global.Write]:
    can Global{Read,Write}:
        name: sview = path[:]
        if open_library(path, 2) is handle:
            %s
            table.handles.push((handle.cast[usize] can Unsafe.PointerCast).u64())
            handle
        else:
            null

def call() -> bool can[Abort.Panic, Memory.Allocate, Global.Read, Global.Write, Unsafe.PointerCast, Unsafe.PointerArithmetic]:
    local: mutable darray[u8] = [0 for _ in 0..<16]
    path: cstr = (&local[0]).cast[cstr]
    return (opened(path) can Global{Read,Write}) is not null
`
	const retained = "call may retain a reference to function-local storage in a global"
	analyzeTreeTestSource(t, "copied_bytes.elisa", fmt.Sprintf(source, "u8", "table.names.extend(name[:])"))
	result := analyzeTreeTestSourceWithSemanticErrors(t, "kept_view.elisa", fmt.Sprintf(source, "sview", "table.names.push(name)"))
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, retained) {
		t.Fatalf("expected global retention diagnostic, got:\n%s", all)
	}
}
