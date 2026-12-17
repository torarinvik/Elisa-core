package semantic

import (
	"strings"
	"testing"
)

// The programs below bind a name to a part of a value that views storage of region `short`,
// in every way the language binds names, and store it into `kept`. Declared before the region,
// kept outlives the storage and the store must be refused; declared inside, it does not and the
// same program must be accepted.

const boundPartPrelude = `
struct Shelf:
    item: mutable view[i64]

struct Case:
    item: view[i64]

struct Row:
    part: view[i64]

struct Maker:
    make: fn() -> view[i64]

enum Choice:
    Left(item: view[i64])
    Right(item: view[i64])

enum Wrapped:
    Empty
    Full(item: Choice)

error Problem:
    Small

def sure(value: view[i64]) -> view[i64] error[Problem]:
    return value

def pair(value: view[i64]) -> (one: view[i64], count: i64):
    return (value, 1)

def chosen(value: view[i64]) -> view[i64]:
    one, count = pair(value)
    return one

def pair_row(value: Row) -> (one: Row, count: i64):
    return (value, 1)

def chosen_row(value: Row) -> Row:
    one, count = pair_row(value)
    return one

def apply(make: fn() -> view[i64]) -> view[i64]:
    return make()
`

// boundPartProgram runs lines inside region `short`, where `items` is a local of the region,
// with `kept` declared outside the region when escapes, else inside it.
func boundPartProgram(lines string, escapes bool) string {
	keptLine := "kept: mutable darray[view[i64]] = [start[0:1]]"
	outer, inner := "        "+keptLine+"\n", ""
	if !escapes {
		outer, inner = "", "            "+keptLine+"\n"
	}
	body := ""
	for _, line := range strings.Split(strings.Trim(lines, "\n"), "\n") {
		body += "            " + line + "\n"
	}
	return boundPartPrelude + `
def main() -> i32:
    can Memory.Allocate, Abort.Panic:
        start: mutable darray[i64] = [1]
` + outer + `        result: mutable i32 = 1
        region short:
            items: mutable darray[i64] = [1, 2, 3]
` + inner + body + `            result <- 0 if kept[0][0] == 1 else 1
        return result
`
}

var boundPartCases = []struct {
	name  string
	lines string
}{
	{"payload of a mutable enum", `
held: mutable Choice = Choice.Right(items[0:1])
match held:
    Choice.Left(one):
        kept[0] <- one
    Choice.Right(one):
        kept[0] <- one`},
	{"either side of an or condition", `
held: Choice = Choice.Right(items[0:1])
if held is Choice.Left(one) or held is Choice.Right(one):
    kept[0] <- one`},
	{"either alternative of an or pattern", `
held: Wrapped = Wrapped.Full(Choice.Right(items[0:1]))
match held:
    Wrapped.Full(Choice.Left(one) | Choice.Right(one)):
        kept[0] <- one
    Wrapped.Empty:
        pass`},
	{"value of an optional match", `
held: view[i64]? = items[0:1]
two: view[i64] = match held:
    null: start[0:1]
    one: one
kept[0] <- two`},
	{"success value of a catch", `
two: view[i64] = catch sure(items[0:1]):
    one: one
    error failure: start[0:1]
kept[0] <- two`},
	{"tail of a value block", `
two: view[i64] =
    one: view[i64] = items[0:1]
    one
kept[0] <- two`},
	{"element field of a loop over tuples", `
held: darray[(one: view[i64], count: i64)] = [(items[0:1], 1)]
for each in held:
    kept[0] <- each.one`},
	{"tuple result destructured in a callee", `
kept[0] <- chosen(items[0:1])`},
	{"struct in a tuple result destructured in a callee", `
kept[0] <- chosen_row(Row{part: items[0:1]}).part`},
	{"result of a closure called by name", `
held: view[i64] = items[0:1]
give = fn () => held
two: view[i64] = give()
kept[0] <- two`},
	{"result of a closure passed to a function", `
held: view[i64] = items[0:1]
kept[0] <- apply(fn () => held)`},
	{"result of a closure kept in a field", `
held: view[i64] = items[0:1]
maker: Maker = Maker{make: fn () => held}
kept[0] <- maker.make()`},
}

func TestBoundPartStoredPastItsRegionIsRefused(t *testing.T) {
	for _, test := range boundPartCases {
		t.Run(test.name, func(t *testing.T) {
			result := analyzeTreeTestSourceWithSemanticErrors(t, "bound_part_escape.elisa", boundPartProgram(test.lines, true))
			if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, `region "short" is freed first`) {
				t.Fatalf("expected the store past region short to be refused, got:\n%s", diagnostics)
			}
		})
	}
}

func TestBoundPartStoredWithinItsRegionIsAccepted(t *testing.T) {
	for _, test := range boundPartCases {
		t.Run(test.name, func(t *testing.T) {
			analyzeTreeTestSource(t, "bound_part_within.elisa", boundPartProgram(test.lines, false))
		})
	}
}

// A later local of the same name turns off element tracking for the container; the loop binder
// must then still hold what one element holds, not the container's whole shape.
func TestLoopBinderFieldKeepsItsRegionWithoutElementTracking(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "loop_binder_field.elisa", `
def main() -> i32:
    can Memory.Allocate, Abort.Panic:
        start: mutable darray[i64] = [1]
        kept: mutable darray[view[i64]] = [start[0:1]]
        region short:
            items: mutable darray[i64] = [1, 2, 3]
            held: darray[(one: view[i64], count: i64)] = [(items[0:1], 1)]
            for each in held:
                kept[0] <- each.one
        region later:
            items: mutable darray[i64] = [1, 2, 3]
            held: darray[(one: view[i64], count: i64)] = [(items[0:1], 1)]
            kept[0] <- start[held[0].count:1]
        return 0 if kept[0][0] == 1 else 1
`)
	if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, `region "short" is freed first`) {
		t.Fatalf("expected the loop binder's field to keep region short, got:\n%s", diagnostics)
	}
}

// A value one of several arms yields takes the first arm's region in its type; the store check
// must also test the regions the other arms live in.
func TestMatchValueWhoseFirstArmLivesLongerIsRefused(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "match_first_arm_longer.elisa", `
def main() -> i32:
    can Memory.Allocate, Abort.Panic:
        start: mutable darray[u8] = [1]
        kept: mutable darray[sview] = [start.as_sview()]
        region short:
            items: mutable darray[u8] = [1, 2, 3]
            held: sview = items.as_sview()
            two: sview = match start.count:
                0: start.as_sview()
                _: held
            kept[0] <- two
        return 0 if kept[0][0].i64() == 1 else 1
`)
	if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, `region "short" is freed first`) {
		t.Fatalf("expected the match value to keep region short, got:\n%s", diagnostics)
	}
}

// A part bound by a pattern names no region in its type; a store into a parameter's field must
// read the region from the part's provenance.
func TestPatternPartStoredIntoParameterFieldIsRefused(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "pattern_part_parameter_field.elisa", boundPartPrelude+`
def made(shelf: mutable Shelf&) -> void:
    can Memory.Allocate, Abort.Panic:
        items: mutable darray[i64] = [1, 2, 3]
        held: Case = Case{item: items[0:1]}
        if held is Case(item: one):
            shelf.item <- one
`)
	if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, "via store into longer-lived storage") {
		t.Fatalf("expected the store into the parameter's field to be refused, got:\n%s", diagnostics)
	}
}

// A call tested by `is` runs once. The bound name views what the call returns; analyzing the
// call again inside the branch would repeat its mutable borrow of `m` and invalidate that view.
func TestCallTestedByIsIsNotAnalyzedAgainInItsBranch(t *testing.T) {
	analyzeTreeTestSource(t, "call_tested_by_is.elisa", `
struct Box:
    items: mutable darray[i64]

def first(m: mutable Box&) -> mutable i64&?:
    return null if m.items.count == 0
    items: mutable darray[i64]& = &m.items
    return &items[0]

def bump(m: mutable Box&) -> void:
    m.items[0] <- m.items[0] + 1

def main() -> i32:
    can Memory.Allocate, Abort.Panic:
        m: mutable Box = Box{items: [1, 2]}
        total: mutable i64 = 0
        if first(m) is got:
            total <- got
        bump(m)
        return 0 if total + m.items[0] == 3 else 1
`)
}
