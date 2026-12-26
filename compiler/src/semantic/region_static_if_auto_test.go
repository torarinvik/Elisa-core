package semantic

import (
	"strings"
	"testing"
)

func TestStaticIfLocalDarrayRegionInference(t *testing.T) {
	source := `def fill(path: mutable darray[u8]&) -> bool can[Memory.Allocate, Abort.Panic, Unsafe.PointerCast]:
    path.resize(8192.usize())
    path_cstr: cstr = (&path[0]).cast[cstr] can Unsafe.PointerCast
    path.push(0)
    return true

def outer(prefix: mutable darray[u8]&) -> bool can[Memory.Allocate, Abort.Panic, Unsafe.PointerCast]:
    static if true:
        storage: mutable darray[u8] = []
        return fill(&storage)
    static else:
        return false
`
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "region_proof_blocker.elisa", source).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("local darray call must infer its region: %s", joined)
	}
}

func TestStaticElseLocalDarrayRegionInference(t *testing.T) {
	source := `def fill(path: mutable darray[u8]&) -> bool can[Memory.Allocate, Abort.Panic]:
    path.resize(8.usize())
    return true

def outer() -> bool can[Memory.Allocate, Abort.Panic]:
    static if false:
        return false
    static else:
        storage: mutable darray[u8] = []
        return fill(&storage)
`
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "region_proof_blocker_else.elisa", source).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("selected static else must infer its local region: %s", joined)
	}
}

func TestStaticElifLocalDarrayRegionInference(t *testing.T) {
	source := `def fill(path: mutable darray[u8]&) -> bool can[Memory.Allocate, Abort.Panic]:
    path.resize(8.usize())
    return true

def outer() -> bool can[Memory.Allocate, Abort.Panic]:
    static if false:
        return false
    static elif true:
        storage: mutable darray[u8] = []
        return fill(&storage)
    static else:
        return false
`
	errs := analyzeTreeTestSourceWithSemanticErrors(t, "region_proof_blocker_elif.elisa", source).Errors()
	if joined := strings.Join(errs, " | "); joined != "" {
		t.Fatalf("selected static elif must infer its local region: %s", joined)
	}
}

// A list built in a static branch lies in the region that the caller provides, as one built in
// a branch of a plain if does, so returning it is no escape.
func TestStaticBranchReturnsAListItBuilt(t *testing.T) {
	source := `def built() -> darray[u8] can[Memory.Allocate, Abort.Panic]:
    static if true:
        storage: mutable darray[u8] = []
        storage.push(1)
        return storage
    static else:
        return []
`
	if errs := analyzeTreeTestSourceWithSemanticErrors(t, "static_branch_built.elisa", source).Errors(); len(errs) != 0 {
		t.Fatalf("a list built in a static branch must be returnable: %v", errs)
	}
}

func TestStaticBranchLocalRegionEscapeRejected(t *testing.T) {
	for want, source := range map[string]string{
		"value escapes its inferred region via return": `def leak() -> view[u8] can[Memory.Allocate, Abort.Panic]:
    static if true:
        storage: mutable darray[u8] = []
        storage.push(1)
        return storage[:]
    static else:
        panic("none")
`,
		`its backing was allocated in local arena "kept"`: `def leak() -> darray[u8] can[Memory.Allocate, Abort.Panic]:
    static if true:
        region kept:
            storage: mutable darray[u8] @kept = []
            storage.push(1)
            return storage
    static else:
        return []
`,
	} {
		errs := analyzeTreeTestSourceWithSemanticErrors(t, "static_branch_escape.elisa", source).Errors()
		if joined := strings.Join(errs, " | "); !strings.Contains(joined, want) {
			t.Fatalf("local storage must not escape through a static branch, want %q, got: %s", want, joined)
		}
	}
}
