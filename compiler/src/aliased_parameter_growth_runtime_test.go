package main

import (
	"strings"
	"testing"
)

const aliasedGrowthPrelude = `struct Holder:
    items: mutable darray[i64]

def grow(values: mutable darray[i64]&) -> void:
    for index in 0..<40:
        values.push(index + 1)

def built() -> darray[i64]:
    [index + 1 for index in 0..<40]

def noise() -> void:
    for round in 0..<20:
        _ =
            others: darray[i64] = [round - index for index in 0..<3000]
            others[3]

def check(values: darray[i64]) -> i64:
    0 if values.count == 40 and values[0] == 1 and values[39] == 40 else 1

`

// A local that stands for a parameter's container grows it in the caller's region, however
// many names lie between them and whichever function does the growing.
func TestParameterGrownThroughAnotherName(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"typed":                 "r: mutable darray[i64]& = p\n    for index in 0..<40:\n        r.push(index + 1)",
		"untyped":               "r = p\n    for index in 0..<40:\n        r.push(index + 1)",
		"chain":                 "q: mutable darray[i64]& = p\n    r: mutable darray[i64]& = q\n    for index in 0..<40:\n        r.push(index + 1)",
		"untyped chain":         "q = p\n    r = q\n    for index in 0..<40:\n        r.push(index + 1)",
		"handed on":             "r: mutable darray[i64]& = p\n    grow(r)",
		"untyped, handed on":    "r = p\n    grow(r)",
		"chain, handed on":      "q: mutable darray[i64]& = p\n    r: mutable darray[i64]& = q\n    can Unsafe.Alias:\n        grow(r)",
		"in one branch, others": "if p.count == 0:\n        r: mutable darray[i64]& = p\n        grow(r)\n    else:\n        r: mutable darray[i64] = []\n        grow(r)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectAliasedGrowthRuns(t, `def fill(p: mutable darray[i64]&) -> void can[Unsafe.Alias]:
    `+body+`

def main() -> i64 can[Unsafe.Alias]:
    values: mutable darray[i64] = []
    fill(&values)
    noise()
    check(values)
`)
		})
	}
}

// The same holds for the name a refinement binds, when that is handed on.
func TestOptionalParameterGrownThroughAnotherName(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"bound by a condition": "if p is r:\n        grow(r)",
		"bound by get":         "r = get p else return\n    grow(r)",
		"bound twice":          "if p is q:\n        r = q\n        grow(r)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectAliasedGrowthRuns(t, `def fill(p: mutable darray[i64]&?) -> void:
    `+body+`

def main() -> i64:
    values: mutable darray[i64] = []
    fill(&values)
    fill(null)
    noise()
    check(values)
`)
		})
	}
}

// Rows built for an aliased container live where the container does.
func TestRowsPushedThroughAnotherName(t *testing.T) {
	t.Parallel()
	for name, declaration := range map[string]string{"typed": "r: mutable darray[darray[i64]]& = p", "untyped": "r = p"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectAliasedGrowthRuns(t, `def fill(p: mutable darray[darray[i64]]&) -> void:
    `+declaration+`
    r.push(built())

def main() -> i64:
    rows: mutable darray[darray[i64]] = []
    fill(&rows)
    noise()
    check(rows[0])
`)
		})
	}
}

// A struct's containers grow in the caller's region through another name of the struct too.
func TestStructFieldGrownThroughAnotherName(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"typed":     "r: mutable Holder& = p\n    for index in 0..<40:\n        r.items.push(index + 1)",
		"untyped":   "r = p\n    for index in 0..<40:\n        r.items.push(index + 1)",
		"chain":     "q: mutable Holder& = p\n    r: mutable Holder& = q\n    for index in 0..<40:\n        r.items.push(index + 1)",
		"handed on": "r: mutable Holder& = p\n    can Unsafe.Alias:\n        grow(&r.items)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			expectAliasedGrowthRuns(t, `def fill(p: mutable Holder&) -> void can[Unsafe.Alias]:
    `+body+`

def main() -> i64 can[Unsafe.Alias]:
    holder: mutable Holder = Holder{items: []}
    fill(&holder)
    noise()
    check(holder.items)
`)
		})
	}
}

// A reference that the function points at something else may stand for a container of another
// region when it grows, whichever comes first in the source.
func TestRepointedReferenceIsNotGrown(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"always":           "r: mutable darray[i64]& = p\n    r <- q\n    r.push(1)",
		"in one branch":    "r: mutable darray[i64]& = p\n    if p.count == 0:\n        r <- q\n    r.push(1)",
		"in a loop":        "r: mutable darray[i64]& = p\n    for index in 0..<40:\n        r.push(index)\n        r <- q",
		"to a call's":      "r: mutable darray[i64]& = p\n    if p.count == 0:\n        r <- either(p, q)\n    r.push(1)",
		"through a chain":  "o: mutable darray[i64]& = p\n    r: mutable darray[i64]& = o\n    if p.count == 0:\n        r <- q\n    r.push(1)",
		"to a struct's":    "r: mutable darray[i64]& = p\n    if p.count == 0:\n        r <- &holder.items\n    r.push(1)",
		"a struct, always": "h: mutable Holder& = holder\n    h <- other\n    h.items.push(1)",
		"a struct, maybe":  "h: mutable Holder& = holder\n    if p.count == 0:\n        h <- other\n    h.items.push(1)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status, output := s4CompileRun(t, aliasedGrowthPrelude+`def either(first: mutable darray[i64]&, second: mutable darray[i64]&) -> mutable darray[i64]&:
    return first if first.count > second.count else second

def fill(p: mutable darray[i64]&, q: mutable darray[i64]&, holder: mutable Holder&, other: mutable Holder&) -> void:
    `+body+`

def main() -> i64:
    0
`)
			if status != "REJECTED" || !strings.Contains(output, "has no region to grow into") {
				t.Fatalf("got status=%s output=%q", status, output)
			}
		})
	}
}

// Another element of the same container lies in the same region, so growth has one to go to.
func TestReferenceKeptInItsRegionIsGrown(t *testing.T) {
	t.Parallel()
	expectAliasedGrowthRuns(t, `def fill(p: mutable darray[darray[i64]]&) -> void:
    p.push([index + 1 for index in 0..<39])
    p.push(built())
    r: mutable darray[i64]& = &p[1]
    if p.count > 1:
        r <- &p[0]
    r.push(40)

def main() -> i64:
    rows: mutable darray[darray[i64]] = []
    fill(&rows)
    noise()
    check(rows[0]) + check(rows[1])
`)
}

// A reference that is only read may stand for anything.
func TestRepointedReferenceIsRead(t *testing.T) {
	t.Parallel()
	expectAliasedGrowthRuns(t, `def longer(p: mutable darray[i64]&, q: mutable darray[i64]&) -> i64:
    p.push(1)
    r: mutable darray[i64]& = p
    if q.count > p.count:
        r <- q
    r.count.i64()

def main() -> i64:
    short: mutable darray[i64] = []
    long: mutable darray[i64] = built()
    40 - longer(&short, &long)
`)
}

func expectAliasedGrowthRuns(t *testing.T, source string) {
	t.Helper()
	if status, output := s4CompileRun(t, aliasedGrowthPrelude+source); status != "RAN" {
		t.Fatalf("got status=%s output=%q", status, output)
	}
}
