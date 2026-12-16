package main

import "testing"

// A position of a tuple is a field with its own type. Through a reference it was taken for an
// element of an array of tuples: a read gave invalid LLVM and a write landed past the tuple.
// A position inside another position could not be written at all.
const tuplePositionPlacesBody = `
struct Box:
    pair: mutable (a: i32, rest: (b: i32, c: i64))

def second(held: (a: i32, b: i64)&) -> i64:
    held[1]

def put(held: mutable (a: i32, b: i64)&) -> void:
    held[0] <- 7
    held[1] <- held[1] + 8

@test
def positions_through_a_reference() -> void:
    can Abort.Panic:
        pair: mutable (a: i32, b: i64) = (4, 5)
        panic("read") if second(pair) != 5
        put(pair)
        panic("write") if pair[0] != 7 or pair[1] != 13

@test
def positions_inside_positions() -> void:
    can Abort.Panic:
        row: mutable (left: (a: i32, b: i64), c: i32) = ((1, 2), 3)
        row[0][1] <- 9
        panic("nested write") if row[0][0] != 1 or row[0][1] != 9 or row[1] != 3
        box: mutable Box = Box{pair: (1, (2, 3))}
        box.pair[1][1] <- 6
        panic("field write") if box.pair[0] != 1 or box.pair[1][0] != 2 or box.pair[1][1] != 6

@test
def positions_of_listed_tuples() -> void:
    can Memory.Allocate, Abort.Panic:
        rows: mutable darray[(a: i32, b: i64)] = [(1, 2), (3, 4)]
        rows[1][0] <- 7
        panic("element write") if rows[0][0] != 1 or rows[1][0] != 7 or rows[1][1] != 4
`

func TestTuplePositionsAreFieldsOfTheirTuple(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "tuple_position_places", tuplePositionPlacesBody)
	assertAllPassed(t, exit, stdout, stderr, "positions_through_a_reference", "positions_inside_positions", "positions_of_listed_tuples")
}
