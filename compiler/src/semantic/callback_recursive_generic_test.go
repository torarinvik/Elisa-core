//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A mutual by-value cycle between generic structs is rejected at the declarations, and the
// fields that close it are cut, so callback-carrying specialization never walks the cycle.
func TestMutualGenericValueCycleIsRejectedBeforeSpecialization(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "mutual_generic_cycle.elisa", `
struct First[T]:
    value: T
    next: Second[T]

struct Second[T]:
    value: T
    next: First[T]

def read(value: First[i64]) -> i64:
    return 42
`)
	errors := strings.Join(result.Errors(), "\n")
	for _, want := range []string{`struct "First" cannot contain "First" by value`, `struct "Second" cannot contain "Second" by value`} {
		if !strings.Contains(errors, want) {
			t.Fatalf("expected %q, got:\n%s", want, errors)
		}
	}
	if strings.Contains(errors, "recursion limit") {
		t.Fatalf("by-value cycle still reached a depth-limited walk:\n%s", errors)
	}
}

func TestMutualGenericReferenceCycleRemainsValid(t *testing.T) {
	analyzeTreeTestSource(t, "mutual_generic_reference.elisa", `
struct First[T]:
    value: mutable T
    next: Second[T]&?

struct Second[T]:
    value: mutable T
    next: First[T]&?

def main() -> i64:
    value: mutable First[i64] = zeroed
    value.value <- 42
    return value.value
`)
}
