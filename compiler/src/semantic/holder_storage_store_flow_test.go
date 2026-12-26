package semantic

import (
	"strings"
	"testing"
)

const holderStorageTypes = `struct Views:
    placed: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []

struct Outer:
    views: mutable Views = Views{}

struct Walk:
    name: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []
    reaching: mutable darray[usize] = []
    outer: mutable usize = 0
    views: mutable Views = Views{}

struct Table:
    numbers: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []
    outer: mutable Outer = Outer{}

`

const holderStorageCaller = `def run(table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        given: darray[i64] = [1, 2]
        table.numbers.push(use(given, table))

`

const holderStorageHelpers = `def follow(walk: mutable Walk&, table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        walk.lists.push(table.numbers)

def METHOD(self: Walk&, table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        table.lists.push(self.name)

def use(given: darray[i64], table: mutable Table&) -> i64:
    can Memory.Allocate, Abort.Panic:
        walk: mutable Walk = Walk{}
        walk.name <- given
        follow(walk, table)
        near: mutable Outer& = &table.outer
        STATEMENT
        near.views.placed.count.i64()

`

// A local that holds parts of a table, and a value of the caller's beside them, may change its
// own storage without storing that value in the table: a number read out of it is no part of the
// table, a list that grows takes and gives nothing back, and a struct that lies in it by value
// belongs to it. What does reach the table is refused, whatever the method is called.
func TestStoreFlowOfAHoldersOwnStorage(t *testing.T) {
	for _, test := range []struct {
		name, method, statement string
		refused                 bool
	}{
		{"a number given to its list", "keep", "walk.reaching.truncate(walk.outer)", false},
		{"a number pushed", "keep", "walk.reaching.push(walk.outer)", false},
		{"a list of its numbers", "keep", "walk.reaching.extend([row for row in 0..<walk.outer])", false},
		{"a struct in it", "keep", "walk.views.placed <- given", false},
		{"a method that stores", "keep", "walk.keep(table)", true},
		{"a method named push", "push", "walk.push(table)", true},
		{"a method named extend", "extend", "walk.extend(table)", true},
		{"a method named truncate", "truncate", "walk.truncate(table)", true},
		{"its value pushed", "keep", "table.lists.push(walk.name)", true},
		{"an element of a list of the table", "keep", "walk.lists <- table.lists\n        walk.lists[0] <- given", true},
		{"such an element in a struct in it", "keep", "walk.views.lists <- table.lists\n        walk.views.lists[0] <- given", true},
		{"a struct behind a reference", "keep", "near.views.placed <- given", true},
	} {
		helpers := strings.NewReplacer("METHOD", test.method, "STATEMENT", test.statement).Replace(holderStorageHelpers)
		end := "def main() -> i64:\n    0\n"
		// The caller asks what `use` stores before or after its body is analysed.
		for order, source := range map[string]string{
			"caller last":  holderStorageTypes + helpers + holderStorageCaller + end,
			"caller first": holderStorageTypes + holderStorageCaller + helpers + end,
		} {
			t.Run(test.name+"/"+order, func(t *testing.T) {
				errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "holder.elisa", source).Errors(), "\n")
				if refused := strings.Contains(errors, "call may store a value in region"); refused != test.refused || !test.refused && errors != "" {
					t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
				}
			})
		}
	}
}
