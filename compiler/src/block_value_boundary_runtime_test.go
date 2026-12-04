package main

import "testing"

// A value block's last value may follow a loop expression and start with `for`, `(`, `[` or
// `-`: the loop's DEDENT ends it, and the next line is a value of its own.
const blockValueBoundaryProgram = `
def looped_twice(count: u32) -> u32:
    before: u32 =
        whole: u32 = for each in 0..<count |total: u32 = 0| -> total:
            total <- total + each
        for each in 0..<count |total: u32 = whole| -> total:
            total <- total + each
    before

def paired(count: i32) -> i32:
    joined, inverted =
        forked: i32 = count
        inverted: i32 = for layer in 0..<3 |status: i32 = forked| -> status:
            status <- status + layer
        (forked * 2, inverted)
    inverted * 10 + joined

def listed(count: i32) -> i32:
    values: i32[2] =
        whole: i32 = for step in 0..<count |total: i32 = 0| -> total:
            total <- total + step
        [whole, 1]
    values[0] * 10 + values[1]

def negated(count: i32) -> i32:
    before: i32 =
        whole: i32 = for step in 0..<count |total: i32 = 0| -> total:
            total <- total + step
        -whole
    before

@test
def block_value_boundary() -> void:
    can Abort.Panic:
        if looped_twice(4) != 12:
            panic("a loop after a loop expression")
        if paired(1) != 42:
            panic("a tuple after a loop expression")
        if listed(4) != 61:
            panic("an array after a loop expression")
        if negated(4) != -6:
            panic("a negation after a loop expression")
`

func TestBlockValueAfterLoopExpression(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "block_value_boundary", blockValueBoundaryProgram)
	assertAllPassed(t, exit, stdout, stderr, "block_value_boundary")
}
