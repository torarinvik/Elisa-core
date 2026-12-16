package semantic

import (
	"strings"
	"testing"
)

const structFieldReturnPrelude = `struct Rows:
    items: mutable darray[i64]
    total: mutable i64 = 0

struct Names:
    index: mutable dict[i64, i64]

struct Outer:
    rows: mutable Rows

def grow(value: i64, rows: mutable Rows&) -> void can[Memory.Allocate, Abort.Panic]:
    rows.items.push(value)

def add(items: mutable darray[i64]&) -> void can[Memory.Allocate, Abort.Panic]:
    items.push(3)

def reset(value: i64, rows: mutable Rows&) -> void can[Memory.Allocate, Abort.Panic]:
    rows.total <- value

def made() -> Rows:
    Rows{items: []}

`

// What grows in a struct built in a region, here or in a helper, lives in that region. Neither the
// struct nor a growable part of it may leave the named region of a block then.
func TestGrownStructReturnedOutOfNamedRegion(t *testing.T) {
	const refused = `value backed by scope-owned region "inner" escapes via return`
	cases := []struct {
		name, result, body string
		refused            bool
	}{
		{"literal", "darray[i64]", "        rows: mutable Rows = Rows{items: []}\n        grow(1, rows)\n        return rows.items\n", true},
		{"call", "darray[i64]", "        rows: mutable Rows = made()\n        grow(1, rows)\n        return rows.items\n", true},
		{"tuple", "(items: darray[i64], count: i64)", "        rows: mutable Rows = made()\n        grow(1, rows)\n        return (rows.items, 1)\n", true},
		{"whole", "Rows", "        rows: mutable Rows = Rows{items: []}\n        grow(1, rows)\n        return rows\n", true},
		{"nested_array", "darray[i64]", "        outer: mutable Outer = Outer{rows: Rows{items: []}}\n        grow(1, outer.rows)\n        return outer.rows.items\n", true},
		{"nested_struct", "Rows", "        outer: mutable Outer = Outer{rows: Rows{items: []}}\n        grow(1, outer.rows)\n        return outer.rows\n", true},
		{"literal_stored", "darray[i64]", "        rows: mutable Rows = Rows{items: []}\n        rows.items <- [1, 2]\n        return rows.items\n", true},
		{"field_lent", "darray[i64]", "        rows: mutable Rows = Rows{items: []}\n        add(rows.items)\n        return rows.items\n", true},
		{"number_set", "darray[i64]", "        rows: mutable Rows = Rows{items: []}\n        reset(1, rows)\n        return rows.items\n", false},
		{"forwarded", "darray[i64]", "        rows: Rows = Rows{items: given}\n        return rows.items\n", false},
		{"slice", "view[i64]", "        rows: mutable Rows = Rows{items: [1, 2]}\n        return rows.items[0:1]\n", true},
		{"slice_local", "view[i64]", "        rows: mutable Rows = Rows{items: [1, 2]}\n        part: view[i64] = rows.items[0:1]\n        return part\n", true},
		{"slice_forwarded", "view[i64]", "        rows: Rows = Rows{items: given}\n        return rows.items[0:1]\n", false},
		{"count", "i64", "        rows: mutable Rows = made()\n        grow(1, rows)\n        return rows.items.count.i64()\n", false},
		{"dictionary", "dict[i64, i64]", "        names: mutable Names = Names{index: {}}\n        names.index <- names.index.put(1, 2)\n        return names.index\n", true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := structFieldReturnPrelude + "def run(given: darray[i64]) -> " + tt.result + " can[Memory.Allocate, Memory.Release, Abort.Panic]:\n    region inner:\n" + tt.body
			found := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, tt.name+".elisa", source).Errors(), "\n")
			if tt.refused != strings.Contains(found, refused) || (!tt.refused && found != "") {
				t.Fatalf("refused should be %v, got: %s", tt.refused, found)
			}
		})
	}
}
