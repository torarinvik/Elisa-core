package main

import (
	"strings"
	"testing"
)

const storeDestinationTypes = `
struct Note:
    name: sview
    line: i64

struct Inner:
    lines: mutable darray[i64]

enum Kept:
    Nothing
    Lines(darray[i64])

struct Table:
    rows: mutable darray[Note]
    lines: mutable darray[i64]
    inner: mutable Inner
    lists: mutable darray[darray[i64]]
    maybe: mutable darray[i64]?
    kept: mutable Kept
    text: mutable dstr

struct File:
    notes: darray[Note]

def filled(count: i64) -> darray[Note]:
    can Memory.Allocate, Abort.Panic:
        for line in 0..<count |out: mutable darray[Note] = []| -> out:
            out.push(Note{name: "n", line: line})

def numbers(count: i64, value: i64) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        for _ in 0..<count |out: mutable darray[i64] = []| -> out:
            out.push(value)

def empty_table() -> Table:
    can Memory.Allocate, Abort.Panic:
        Table{rows: [], lines: [], inner: Inner{lines: []}, lists: [[0]], maybe: null, kept: Kept.Nothing, text: []}
`

// Every value that a function writes out and stores behind a reference with a named region outlives
// the function, though the function also has a region of its own for what it needs meanwhile.
const storeDestinationProgram = storeDestinationTypes + `
def prepare[@file, @destination](file: File& @file, table: mutable Table& @destination) -> void:
    can Memory.Allocate, Abort.Panic:
        scratch: darray[Note] = filled(5)
        count: i64 = scratch.count.i64()
        table.rows <- [note for note in file.notes if note.line > 2]
        table.lines <- [number for number in 0..<50]
        table.inner <- Inner{lines: [count, 7]}
        table.lists[0] <- [count, 8]
        table.maybe <- [count, 9]
        table.kept <- Kept.Lines([count, 10])
        table.text <- "abcdef"

@test
def stored_values_live() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        file: File = File{notes: filled(50000)}
        table: mutable Table = empty_table()
        table <- prepare(file, table)
        other: darray[i64] = numbers(50000, 77)
        assert(other.len == 50000 and table.rows.len == 49997 and table.lines.len == 50)
        lines: i64 = for note in table.rows |sum: i64 = 0| -> sum:
            sum += note.line
        assert(lines == 1249975000 - 3)
        numbers_sum: i64 = for number in table.lines |sum: i64 = 0| -> sum:
            sum += number
        assert(numbers_sum == 1225)
        assert(table.inner.lines[0] == 5 and table.inner.lines[1] == 7)
        assert(table.lists[0][0] == 5 and table.lists[0][1] == 8)
        if table.maybe is found:
            assert(found[1] == 9)
        match table.kept:
            Kept.Lines(lines):
                assert(lines[1] == 10)
            Kept.Nothing:
                assert(false)
        assert(table.text.len == 6 and table.text[5] == 102)
`

func TestStoredLiteralsLieInTheRegionOfTheirPlace(t *testing.T) {
	runStoreDestinationProgram(t, storeDestinationProgram, "stored_values_live")
}

// The same for a local outside the loop whose body has a region of its own, and for a result in a
// named region.
func TestLiteralsStoredInOuterLocalsOutliveTheLoop(t *testing.T) {
	runStoreDestinationProgram(t, storeDestinationTypes+`
def gathered(count: i64) -> i64:
    can Memory.Allocate, Abort.Panic:
        made: mutable Inner = Inner{lines: []}
        table: mutable Table = empty_table()
        for turn in 0..<count |made, table|:
            scratch: darray[Note] = filled(5000)
            if turn == 0:
                made.lines <- [scratch.count.i64(), 5]
                table.inner <- Inner{lines: [number for number in 0..<scratch.count.i64()]}
                table.lists[0] <- [scratch.count.i64(), 6]
        made.lines[0] + table.inner.lines[4999] + table.lists[0][1]

def result_in[@place](table: Table& @place, count: i64) -> darray[i64] @place:
    can Memory.Allocate, Abort.Panic:
        scratch: darray[Note] = filled(count)
        [scratch.count.i64(), table.rows.len.i64(), 12]

@test
def outer_values_live() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        assert(gathered(4) == 5000 + 4999 + 6)
        table: Table = empty_table()
        result: darray[i64] = result_in(table, 50000)
        other: darray[i64] = numbers(50000, 77)
        assert(other.len == 50000 and result[0] == 50000 and result[2] == 12)
`, "outer_values_live")
}

func runStoreDestinationProgram(t *testing.T, program, name string) {
	t.Helper()
	t.Setenv("ASAN_OPTIONS", "detect_leaks=0:abort_on_error=1")
	exit, stdout, stderr := runStressProgram(t, name, program, "-link", "-fsanitize=address")
	if strings.Contains(stderr, "clang not available") {
		t.Skip("clang not available")
	}
	assertAllPassed(t, exit, stdout, stderr, name)
}

// Where the place names no region that the function could build in, the store is refused.
func TestLiteralStoredInAPlaceWithoutAKnownRegionIsRefused(t *testing.T) {
	for name, store := range map[string]string{
		"text":             `table.text <- "abcdef"`,
		"element":          "table.lists[0] <- [count, 8]",
		"comprehension":    "table.lists[0] <- [number for number in 0..<count]",
		"value of a block": "table.lists[0] <-\n            more: i64 = count + 1\n            [more, 8]",
	} {
		t.Run(name, func(t *testing.T) {
			expectEnumProgramError(t, "store_destination.elisa", storeDestinationTypes+`
def prepare(table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        scratch: darray[Note] = filled(5)
        count: i64 = scratch.count.i64()
        `+store+`

def main() -> i32:
    0
`, "value escapes its inferred region via store into longer-lived storage")
		})
	}
}
