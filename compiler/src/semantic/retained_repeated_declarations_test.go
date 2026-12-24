//go:build cgo

package semantic

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

const repeatedDeclarationsSource = `struct Entry:
    value: u32

struct Bag:
    entries: mutable darray[Entry]

module Bags:
    public:
        def add(bag: mutable Bag&, value: u32) -> void:
            return

        def add_twice(bag: mutable Bag&, value: u32) -> void:
            add(bag, value)
            add(bag, value)

def fill(rows: mutable darray[u32]&, value: u32) -> void:
    return

def fill_through(rows: mutable darray[u32]&, value: u32) -> void:
    fill(rows, value)

def main() -> int:
    bag: mutable Bag = Bag{entries: []}
    Bags::add_twice(bag, 3)
    rows: mutable darray[u32] = []
    fill_through(rows, 4)
    return 0
`

// TestAnEditedBodyThatChangesItsDeclarationIsFollowed edits bodies so that the parameters a
// function grows, and with them its hidden region parameters, come and go. The update must follow
// and end in the state that a fresh analysis has.
func TestAnEditedBodyThatChangesItsDeclarationIsFollowed(t *testing.T) {
	grows := func(source string) string {
		return strings.Replace(source, "        def add(bag: mutable Bag&, value: u32) -> void:\n            return\n",
			"        def add(bag: mutable Bag&, value: u32) -> void:\n            bag.entries.push(Entry{value: value})\n", 1)
	}
	fills := func(source string) string {
		return strings.Replace(source, "def fill(rows: mutable darray[u32]&, value: u32) -> void:\n    return\n",
			"def fill(rows: mutable darray[u32]&, value: u32) -> void:\n    rows.push(value)\n", 1)
	}
	plain := repeatedDeclarationsSource
	steps := []string{fills(plain), fills(grows(plain)), grows(plain), plain, grows(fills(plain)), plain}
	options := AnalyzeOptions{}
	_, retained := AnalyzeRetained(retainedParse(t, plain), retainedParse(t, plain), []byte(plain), options)
	if retained == nil {
		t.Fatal("analysis was not retained")
	}
	repeated := 0
	for i, source := range steps {
		updated, err := retained.Update(retainedParse(t, source), retainedParse(t, source), []byte(source))
		if err != nil {
			t.Fatalf("step %d fell back: %v", i, err)
		}
		fresh := AnalyzeWithOptions(retainedParse(t, source), options)
		if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
			t.Fatalf("step %d disagrees with a fresh analysis\nretained:\n%s\nfresh:\n%s", i, got, want)
		}
		assertSameDeclarations(t, fresh, updated)
		repeated += retained.LastStats.Removed
	}
	if repeated == 0 {
		t.Fatal("no step changed a declaration: the fixture lost its purpose")
	}
}

// assertSameDeclarations compares what both analyses say about each function: its hidden
// parameters, its type, what it stores and builds, and its effects.
func assertSameDeclarations(t testing.TB, cold, warm *Result) {
	t.Helper()
	describe := func(result *Result) string {
		var functions []string
		for fn, symbol := range result.analyzer.funcDeclSymbols {
			row, _ := symbol.Type.(*FuncType)
			if row == nil {
				continue
			}
			functions = append(functions, fmt.Sprintf("%s at line %d: %q, performs %q, region-polymorphic %t",
				symbol.Name, fn.Pos().Line, result.analyzer.preBodyFunctionFingerprint(fn), row.Permissions, row.RegionPolymorphic))
		}
		sort.Strings(functions)
		return strings.Join(functions, "\n")
	}
	if got, want := describe(warm), describe(cold); got != want {
		t.Fatalf("the update declares\n%s\na fresh analysis declares\n%s", got, want)
	}
}
