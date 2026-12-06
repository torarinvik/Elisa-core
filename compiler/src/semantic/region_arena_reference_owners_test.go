package semantic

import (
	"strings"
	"testing"
)

const arenaReferenceResetPrelude = `extern opaque_reset(target: mutable Arena&) -> void
extern opaque_peek(target: Arena&) -> i64

`

func arenaReferenceDiagnostics(t *testing.T, name, body string) string {
	t.Helper()
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, name+".elisa", arenaReferenceResetPrelude+body, AnalyzeOptions{})
	return allDiagnostics(result)
}

// A callee handed the arena as `mutable Arena&` may reset it, so a value allocated from
// the arena reference before the call cannot be read after it.
func TestArenaReferenceOpaqueResetInvalidatesAllocatedValue(t *testing.T) {
	diag := arenaReferenceDiagnostics(t, "arena_reference_opaque_reset", `
def leak() -> i64 can[Abort.Panic, Memory.Allocate]:
    arena: mutable Arena = zeroed
    alloc: mutable Arena& = &arena
    values: mutable darray[i64] @alloc = [65]
    opaque_reset(alloc)
    return values[0]
`)
	if !strings.Contains(diag, "may reset arena") {
		t.Fatalf("expected a use-after-reset diagnostic, got:\n%s", diag)
	}
}

// A reset through an alias of the arena reference invalidates values allocated through
// the original name.
func TestArenaReferenceAliasResetInvalidatesAllocatedValue(t *testing.T) {
	diag := arenaReferenceDiagnostics(t, "arena_reference_alias_reset", `
def leak() -> i64 can[Abort.Panic, Memory.Allocate]:
    arena: mutable Arena = zeroed
    alloc: mutable Arena& = &arena
    values: mutable darray[i64] @alloc = [65]
    alias: mutable Arena& = alloc
    opaque_reset(alias)
    return values[0]
`)
	if !strings.Contains(diag, "may reset arena") {
		t.Fatalf("expected a use-after-reset diagnostic, got:\n%s", diag)
	}
}

// Reading before the call, and passing the arena read-only, stay accepted.
func TestArenaReferenceReadOnlyUseKeepsAllocatedValue(t *testing.T) {
	diag := arenaReferenceDiagnostics(t, "arena_reference_read_only", `
def fine() -> i64 can[Abort.Panic, Memory.Allocate]:
    arena: mutable Arena = zeroed
    alloc: mutable Arena& = &arena
    values: mutable darray[i64] @alloc = [65]
    first: i64 = values[0]
    seen: i64 = opaque_peek(alloc)
    opaque_reset(alloc)
    return first + seen
`)
	if strings.Contains(diag, "may reset arena") {
		t.Fatalf("expected no use-after-reset diagnostic, got:\n%s", diag)
	}
}
