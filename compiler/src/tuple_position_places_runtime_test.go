package main

import "testing"

// A position of a tuple is a field with its own type. Through a reference it was taken for an
// element of an array of tuples: a read gave invalid LLVM.
const tuplePositionPlacesBody = `
struct Point:
    x: mutable i64
    y: i64

def second(held: (a: i32, b: i64)&) -> i64:
    held[1]

def seen(value: i64&) -> i64:
    value

@test
def positions_through_a_reference() -> void:
    can Abort.Panic:
        pair: (a: i32, b: i64) = (4, 5)
        panic("read") if second(pair) != 5
        panic("borrow") if seen(&pair[1]) != 5

@test
def mutable_field_of_a_position() -> void:
    can Abort.Panic:
        row: mutable (left: i32, point: Point) = (3, Point{x: 1, y: 2})
        row[1].x <- 9
        panic("write") if row[0] != 3 or row[1].x != 9 or row.point.y != 2
`

func TestTuplePositionsAreFieldsOfTheirTuple(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "tuple_position_places", tuplePositionPlacesBody)
	assertAllPassed(t, exit, stdout, stderr, "positions_through_a_reference", "mutable_field_of_a_position")
}
