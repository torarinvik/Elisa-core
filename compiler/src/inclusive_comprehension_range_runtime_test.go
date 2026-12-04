package main

import "testing"

// An inclusive range `first..=last` in a comprehension or a fold head counts upward only, as
// the same range in a `for` loop does: it yields nothing when `last` is below `first`, and it
// stops after `last` when `last` is the type's maximum.
const inclusiveComprehensionRangeProgram = `
def looped(first: i64, last: i64) -> i64:
    for value in first..=last |count: i64 = 0| -> count:
        count <- count + 1

def listed(first: i64, last: i64) -> i64 can[Memory.Allocate]:
    values: darray[i64] = [value for value in first..=last]
    values.count.i64()

def total(first: i64, last: i64) -> i64:
    (sum + value for value in first..=last with sum: i64 = 0)

def bytes(first: u8, last: u8) -> i64 can[Memory.Allocate]:
    values: darray[u8] = [value for value in first..=last]
    values.count.i64()

@test
def inclusive_comprehension_range() -> void:
    can Memory.Allocate, Abort.Panic:
        if listed(3, 1) != looped(3, 1) or listed(3, 1) != 0:
            panic("a descending inclusive comprehension range yields nothing, as a for loop does")
        if listed(1, 3) != 3:
            panic("an ascending inclusive comprehension range yields both ends")
        if total(3, 1) != 0 or total(1, 3) != 6:
            panic("an inclusive fold range counts upward only")
        if bytes(250, 255) != 6 or bytes(0, 255) != 256:
            panic("an inclusive range ending at the type's maximum stops there")
`

func TestInclusiveComprehensionRangeCountsUpward(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "inclusive_comprehension_range", inclusiveComprehensionRangeProgram)
	assertAllPassed(t, exit, stdout, stderr, "inclusive_comprehension_range")
}
