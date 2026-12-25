package semantic

import (
	"strings"
	"testing"
)

const callResultFieldSource = `global region source

enum Node layout(handle: u32) @source:
    pass

enum Value is Node:
    Absent
    List(parts: darray[Value] @source)
    Number(number: i64)
    Pair(first: Value, second: Value)

struct Named:
    name: i64
    made_from: Value = Value.Absent
    numbers: mutable darray[i64] = []

struct Row:
    value: Value

struct Table:
    numbers: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []
    rows: mutable darray[Row] = []

struct Both:
    place: Named
    table: mutable Table&

def binding(name: i64, locals: darray[Named]&, table: Table&) -> (found: bool, place: Named):
    can Memory.Allocate, Abort.Panic:
        return (true, locals[0]) if locals.count > 0 and table.numbers.count.i64() >= name
        (false, Named{name: 0})

def both(locals: darray[Named]&, table: mutable Table&) -> Both:
    can Memory.Allocate, Abort.Panic:
        Both{place: locals[0], table: table}

def keep(numbers: darray[i64], table: mutable Table&) -> void:
    can Memory.Allocate:
        table.lists.push(numbers)

def note(value: Value, locals: darray[Named]&, table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        match value:
            Value.Number(number):
                GIVEN
            Value.Pair(first, second):
                inner: darray[Named] = [local for local in locals]
                note(second, inner, table)
            _:
                table.rows.push(Row{value: value})

def main() -> i64:
    0
`

// A field of what a call returns carries what its type and the call's result allow, the same as
// if it had a name of its own. A field that holds a list of the inner block is still refused.
func TestStoreFlowOfAFieldOfACallResult(t *testing.T) {
	for name, test := range map[string]struct {
		given   string
		refused bool
	}{
		"a node":                  {"note(binding(number, locals, table).place.made_from, locals, table)", false},
		"a node with a name":      {"made_from: Value = binding(number, locals, table).place.made_from\n                note(made_from, locals, table)", false},
		"a node beside the table": {"note(both(locals, table).place.made_from, locals, table)", false},
		"a list":                  {"keep(binding(number, locals, table).place.numbers, table)", true},
		"a list beside the table": {"keep(both(locals, table).place.numbers, table)", true},
	} {
		t.Run(name, func(t *testing.T) {
			source := strings.Replace(callResultFieldSource, "GIVEN", test.given, 1)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "field.elisa", source).Errors(), "\n")
			if refused := strings.Contains(errors, "call may store a value in region"); refused != test.refused || !test.refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
			}
		})
	}
}
