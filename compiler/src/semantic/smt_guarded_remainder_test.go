package semantic

import "testing"

const guardedRemainderRequires = `
def rows_of(values: view[f32], width: view[f32]) -> usize:
    requires width.len > 0 and values.len % width.len == 0
    return values.len / width.len

def split(total: usize, parts: usize) -> usize:
    requires parts > 0 and total / parts >= 1
    return total / parts
`

// The divisor is non-zero only by the goal's own first conjunct.
func TestSMTRemainderUsesTheGoalsNonZeroDivisor(t *testing.T) {
	src := guardedRemainderRequires + `
def whole_rows() -> usize:
    width: f32[2] = zeroed
    values: f32[6] = zeroed
    return rows_of(values[:], width[:])

def empty_rows() -> usize:
    width: f32[2] = zeroed
    empty: view[f32] = width[0:0]
    return rows_of(empty, width[:])

def halves() -> usize:
    return split(8.usize(), 2.usize())
`
	result := analyzeContractStrict(t, "guarded_remainder.elisa", src)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected remainders with a goal-guarded divisor to discharge: %v", errors)
	}
}

// A zero divisor must never satisfy the remainder or quotient through SMT's total mod and div.
func TestSMTRemainderWithZeroDivisorIsRefused(t *testing.T) {
	src := guardedRemainderRequires + `
def misaligned_rows() -> usize:
    width: f32[4] = zeroed
    values: f32[6] = zeroed
    return rows_of(values[:], width[:])

def no_width() -> usize:
    width: f32[2] = zeroed
    empty: view[f32] = width[0:0]
    return rows_of(width[:], empty)

def unguarded(values: view[f32], width: view[f32]) -> bool:
    return values.len % width.len == 0
`
	result := analyzeContractStrict(t, "guarded_remainder_refused.elisa", src)
	if preconditionFailures(result.Errors()) != 2 {
		t.Fatalf("expected the misaligned and zero-width calls to fail: %v", result.Errors())
	}
}
