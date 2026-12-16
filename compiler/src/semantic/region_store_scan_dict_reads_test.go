package semantic

import (
	"strings"
	"testing"
)

// storeScanDictReadSource is a recursive type_of that hands a scope of its own and the shared
// table down, and a helper family_of that looks a row of the table up. The helper is declared
// first or last, so type_of is scanned after or before analysis lowered the lookup. lookup is the
// condition of the helper, and stored what type_of pushes into the table.
func storeScanDictReadSource(helperFirst bool, lookup, stored string) string {
	helper := `def family_of(tree: Tree, table: Table&) -> sview @source:
    can Abort.Panic:
        if ` + lookup + `:
            return table.families[0]
        return ""

`
	caller := `def type_of(scope: mutable Scope&, table: mutable Table&, depth: u32) -> u32:
    can Abort.Panic, Memory.Allocate:
        return 0 if depth > 9
        ` + stored + `
        arm: mutable Scope = Scope{trees: [entry for entry in scope.trees], types: [kind for kind in scope.types]}
        arm.types.push(type_of(arm, table, depth + 1))
        return arm.types[0]

`
	if helperFirst {
		return storeScanDictReadTypes + helper + caller
	}
	return storeScanDictReadTypes + caller + helper
}

const storeScanDictReadTypes = `global region source

def arena_dict_get[K, T](m: dict[K, T]&, key: K) -> T&?:
    return null

def arena_dict_get[K, T](m: mutable dict[K, T]&, key: K) -> mutable T&?:
    return null

def arena_dict_contains[K, T](m: dict[K, T]&, key: K) -> bool:
    return false

struct Tree:
    names: mutable darray[sview]
    offset: u32

struct Table:
    rows: mutable dict[u32, u32]
    families: mutable darray[sview @source]
    kept: mutable darray[Tree]

struct Scope:
    trees: mutable darray[Tree]
    types: mutable darray[u32]

`

func TestStoreScanReadsADictLookupAlikeBeforeAndAfterItsBodyIsAnalysed(t *testing.T) {
	for name, lookup := range map[string]string{
		"get":      "table.rows.get(tree.offset) is row",
		"contains": "table.rows.contains(tree.offset)",
	} {
		for order, helperFirst := range map[string]bool{"helper first": true, "helper last": false} {
			t.Run(name+", "+order, func(t *testing.T) {
				accepted := storeScanDictReadSource(helperFirst, lookup, "table.families.push(family_of(scope.trees[0], table))")
				if errors := storeScanCycleErrors(t, accepted); len(errors) != 0 {
					t.Errorf("only program-lived names reach the table, but: %q", errors)
				}
				refused := storeScanDictReadSource(helperFirst, lookup, "table.kept.push(scope.trees[0])")
				errors := storeScanCycleErrors(t, refused)
				if len(errors) == 0 || !strings.Contains(errors[0], "longer-lived storage") {
					t.Errorf("a tree of the inner scope is kept in the table, but: %q", errors)
				}
			})
		}
	}
}

// A function that only shares the name of a runtime helper is judged by its own body.
func TestStoreScanTrustsOnlyDictHelpers(t *testing.T) {
	source := `struct Table:
    lists: mutable darray[darray[sview]] = []

def arena_dict_get(table: mutable Table&, names: darray[sview]) -> void:
    can Memory.Allocate:
        table.lists.push(names)

def relay(table: mutable Table&, names: darray[sview]) -> void:
    can Memory.Allocate:
        arena_dict_get(table, names)

def run(table: mutable Table&, name: sview) -> void:
    can Memory.Allocate:
        names: darray[sview] = [name]
        relay(table, names)
`
	if errors := storeScanCycleErrors(t, source); len(errors) == 0 || !strings.Contains(errors[0], "longer-lived storage") {
		t.Fatalf("the table keeps a list of run, but: %q", errors)
	}
}
