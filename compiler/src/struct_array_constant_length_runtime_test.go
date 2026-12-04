package main

import "testing"

// A struct that takes no generic arguments, followed by a constant in brackets, is a fixed-size
// array of that struct (docs/04: `T[N]` is the short fixed-array form for any `T`), as
// `Place[3]` and `u32[COUNT]` already are. Inside a module the struct and the constant are
// named by their short names.
const structArrayConstantLengthProgram = `
const COUNT: usize = 3

struct Place:
    row: u32
    column: u32

module Board:
    public:
        const SIDE: usize = 2

        struct Cell:
            mark: u32

        def marked(cells: Cell[SIDE]) -> u32:
            can Abort.Panic:
                cells[0].mark + cells[1].mark

def total(places: Place[COUNT]) -> u32:
    can Abort.Panic:
        places[0].row + places[1].column + places[2].row

@test
def struct_array_constant_length() -> void:
    can Abort.Panic:
        places: Place[COUNT] = [Place{row: 1, column: 2}, Place{row: 3, column: 4}, Place{row: 5, column: 6}]
        if total(places) != 10:
            panic("a struct array whose length is a constant")
        cells: Board::Cell[Board::SIDE] = [Board::Cell{mark: 7}, Board::Cell{mark: 8}]
        if Board::marked(cells) != 15:
            panic("a module's struct array whose length is the module's constant")
`

func TestStructArrayWithConstantLength(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "struct_array_constant_length", structArrayConstantLengthProgram)
	assertAllPassed(t, exit, stdout, stderr, "struct_array_constant_length")
}
