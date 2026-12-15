package main

import (
	"strings"
	"testing"
)

const forwardedStoragePrelude = `struct Item:
    values: darray[i64]

def built(first: i64) -> darray[i64]:
    [first + index for index in 0..<50]

def made(first: i64) -> Item:
    Item{values: built(first)}

def same(values: darray[i64]) -> darray[i64]:
    return values

def inner_of(item: Item) -> darray[i64]:
    return item.values

def keep(kept: mutable darray[darray[i64]]&, values: darray[i64]) -> void:
    kept.push(values)

def keep_later(kept: mutable darray[darray[i64]]&, values: darray[i64]) -> void:
    renamed: darray[i64] = values
    keep(kept, renamed)

def keep_item(kept: mutable darray[Item]&, item: Item) -> void:
    kept.push(item)

def keep_twice(kept: mutable darray[darray[i64]]&, other: mutable darray[darray[i64]]&, values: darray[i64]) -> void:
    kept.push(values)
    other.push(values)

def keep_swapped(kept: mutable darray[darray[i64]]&, first: darray[i64], second: darray[i64], swaps: i64) -> void:
    if swaps > 0:
        keep_swapped(kept, second, first, swaps - 1)
    else:
        kept.push(first)

def noise() -> void:
    for round in 0..<20:
        _ =
            others: darray[i64] = [round - index for index in 0..<3000]
            others[3]

`

// A value that one call builds and another returns lives as long as what is returned.
func TestReturnedCallKeepsItsArgumentsStorage(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"call":            "return same(built(10))",
		"two calls":       "return same(same(built(10)))",
		"implicit return": "same(built(10))",
		"method call":     "return built(10).same()",
		"copy":            "source: darray[i64] = built(10)\n    return same(clone(source))",
		"comprehension":   "return same([10 + index for index in 0..<50])",
		"local":           "given: darray[i64] = same(built(10))\n    return given",
		"field":           "return made(10).values",
		"field of struct": "return inner_of(Item{values: built(10)})",
		"struct":          "return inner_of(made(10))",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectForwardedStorageRuns(t, `def outer() -> darray[i64]:
    `+body+`

def main() -> i64:
    values: darray[i64] = outer()
    noise()
    values[0] - 10 + values[49] - 59
`)
		})
	}
}

// A value handed to a function that stores it in its caller's container lives there.
func TestKeptArgumentIsBuiltWhereItIsKept(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"call":            "keep(kept, built(10))",
		"local":           "source: darray[i64] = built(10)\n    keep(kept, source)",
		"copy":            "source: darray[i64] = built(10)\n    keep(kept, clone(source))",
		"copied local":    "source: darray[i64] = built(10)\n    copied: darray[i64] = clone(source)\n    keep(kept, copied)",
		"comprehension":   "keep(kept, [10 + index for index in 0..<50])",
		"loop":            "for round in 0..<1:\n        source: darray[i64] = built(10)\n        keep(kept, clone(source))",
		"two levels down": "source: darray[i64] = built(10)\n    keep_later(kept, clone(source))",
		"named arguments": "source: darray[i64] = built(10)\n    keep(values: clone(source), kept: kept)",
		"swapped":         "other: darray[i64] = built(90)\n    keep_swapped(kept, other, built(10), 1)",
		"pushed copy":     "source: darray[i64] = built(10)\n    kept.push(clone(source))",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectForwardedStorageRuns(t, `def drive(kept: mutable darray[darray[i64]]&) -> void:
    `+body+`

def main() -> i64:
    kept: mutable darray[darray[i64]] = []
    drive(kept)
    noise()
    kept[0][0] - 10 + kept[0][49] - 59
`)
		})
	}
	t.Run("struct around a copy", func(t *testing.T) {
		t.Parallel()
		expectForwardedStorageRuns(t, `def drive(kept: mutable darray[Item]&) -> void:
    source: darray[i64] = built(10)
    keep_item(kept, Item{values: clone(source)})

def main() -> i64:
    kept: mutable darray[Item] = []
    drive(kept)
    noise()
    kept[0].values[0] - 10 + kept[0].values[49] - 59
`)
	})
}

// Two containers may live in different regions, and the value can be built in only one.
func TestArgumentKeptInTwoContainersIsRefused(t *testing.T) {
	t.Parallel()
	for name, argument := range map[string]string{"call": "built(10)", "copy": "clone(source)", "local": "source"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status, output := s4CompileRun(t, forwardedStoragePrelude+`def drive(kept: mutable darray[darray[i64]]&, other: mutable darray[darray[i64]]&) -> void:
    source: darray[i64] = built(10)
    keep_twice(kept, other, `+argument+`)

def main() -> i64:
    kept: mutable darray[darray[i64]] = []
    other: mutable darray[darray[i64]] = []
    drive(kept, other)
    0
`)
			if status != "REJECTED" || !strings.Contains(output, "call may store a value in region") {
				t.Fatalf("got status=%s output=%q", status, output)
			}
		})
	}
}

func expectForwardedStorageRuns(t *testing.T, program string) {
	t.Helper()
	if status, output := s4CompileRun(t, forwardedStoragePrelude+program); status != "RAN" {
		t.Fatalf("got status=%s output=%q", status, output)
	}
}
