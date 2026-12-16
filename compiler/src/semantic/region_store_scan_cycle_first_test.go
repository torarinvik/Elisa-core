package semantic

import (
	"testing"

	"elisacore/src/ast"
)

// Only outer stores names; middle and inner reach it through each other, and inner calls both
// back. Asked for outer first, the search meets two open frames inside inner. Remembering only
// the deeper one, middle, made middle's answer final while it still rested on the assumption that
// outer stores nothing, so a later call of middle was accepted although names escape through it.
func storeScanNestedCycleSource(stored string) string {
	return `struct Table:
    lists: mutable darray[darray[sview]] = []

def outer(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        if n > 0:
            middle(table, names, n - 1)
        ` + stored + `

def middle(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        if n > 0:
            inner(table, names, n - 1)

def inner(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        if n > 1:
            middle(table, names, n - 1)
        if n > 0:
            outer(table, names, n - 1)
`
}

func TestStoreScanCycleModesDoNotDependOnTheMemberAskedFirst(t *testing.T) {
	members := []string{"outer", "middle", "inner"}
	for _, test := range []struct {
		name, stored string
		want         storeMode
	}{
		{"nothing stored", "table.lists.push([])", storeNone},
		{"names stored", "table.lists.push(names)", storeHeader},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, first := range members {
				result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_nested_cycle.elisa", storeScanNestedCycleSource(test.stored), AnalyzeOptions{})
				a := result.analyzer
				a.currentScope = a.globalScope
				a.storeScanCache = nil
				ask := func(member string) storeMode {
					return a.calleeStoreModeInto(storeScanFindFunc(t, result, member), 1, 0)
				}
				ask(first)
				for _, member := range members {
					if got := ask(member); got != test.want {
						t.Errorf("after %s first: %s stores names with mode %d, want %d", first, member, got, test.want)
					}
				}
			}
		})
	}
}

// A call names a member of the cycle by its original declaration. What the view of that member
// answers must not be remembered for the original, whose finished body callers read later.
func TestStoreScanCycleKeepsFactsOfViewsApartFromFinishedBodies(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_nested_cycle.elisa", storeScanNestedCycleSource("table.lists.push(names)"), AnalyzeOptions{})
	a := result.analyzer
	a.currentScope = a.globalScope
	a.storeScanParamWriteCache, a.storeScanParamFactsCache = nil, nil
	cycles := storeScanCycles{cycleOf: map[*ast.FuncDecl]int{}, current: 1, views: map[*ast.FuncDecl]*storeScanCycleView{}}
	original := map[*ast.FuncDecl]*ast.FuncDecl{}
	for _, name := range []string{"outer", "middle", "inner"} {
		member := storeScanFindFunc(t, result, name)
		view := copyASTDecl(member).(*ast.FuncDecl)
		a.funcDeclSymbols[view] = a.funcDeclSymbols[member]
		cycles.cycleOf[member] = 1
		cycles.views[member] = &storeScanCycleView{decl: view, read: true}
		original[view] = member
	}
	a.parallel = &parallelWorkerState{storeScanCycles: cycles, original: original}
	if !a.storeScanParamReaches(storeScanShareKey(storeScanFindFunc(t, result, "middle"), 0, 1)) {
		t.Error("middle stores names into the table through outer")
	}
	if len(a.storeScanParamFactsCache) < 2 {
		t.Errorf("the answer rests on %d functions, want middle and those it calls", len(a.storeScanParamFactsCache))
	}
	for key := range a.storeScanParamFactsCache {
		if cycles.cycleOf[key.decl] != 0 {
			t.Errorf("facts of the view of %s are kept for its finished body", key.decl.Name)
		}
	}
	for key := range a.storeScanParamWriteCache {
		if cycles.cycleOf[key.decl] != 0 {
			t.Errorf("the answer of the view of %s is kept for its finished body", key.decl.Name)
		}
	}
}

// search scans relay before it finds its own store, so relay rests on the assumption that entry,
// the first frame, stores nothing. Scanned again, search meets its own store first and reads
// nothing of entry, which then closes after one pass without having confirmed the assumption.
// Keeping relay's answer for good accepted every later call of relay although names escape.
func TestStoreScanCycleDropsAnswersThatRestOnARefutedAssumption(t *testing.T) {
	const source = `struct Table:
    lists: mutable darray[darray[sview]] = []

def entry(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        search(table, names, n)

def search(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        if n > 1:
            search(table, names, n - 1)
        if n > 0:
            relay(table, names, n - 1)
        table.lists.push(names)

def relay(table: mutable Table&, names: darray[sview], n: i64) -> void:
    can Memory.Allocate, Abort.Panic:
        entry(table, names, n)
`
	members := []string{"entry", "search", "relay"}
	for _, first := range members {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_refuted_assumption.elisa", source, AnalyzeOptions{})
		a := result.analyzer
		a.currentScope = a.globalScope
		a.storeScanCache = nil
		for _, member := range append([]string{first}, members...) {
			if got := a.calleeStoreModeInto(storeScanFindFunc(t, result, member), 1, 0); got != storeHeader {
				t.Errorf("after %s first: %s stores names with mode %d, want %d", first, member, got, storeHeader)
			}
		}
	}
}
