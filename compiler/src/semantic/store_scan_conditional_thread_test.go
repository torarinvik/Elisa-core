package semantic

import (
	"strings"
	"testing"
)

// A conditional assignment whose arms end in void calls threads its target: the
// assignment stores nothing beyond what those calls store. `resolve` and `walk`
// call each other, so `resolve` is checked against a `walk` not yet analyzed.
func conditionalThreadStoreSource(walk string) string {
	return `struct Table:
    names: mutable darray[sview] = []
    depth: mutable i64 = 0
    kept: mutable view[sview] = []

def resolve[@table](table: mutable Table& @table, first: sview @table) -> void:
    can Memory.Allocate, Abort.Panic:
        names: mutable darray[sview @table] = []
        names.push(first)
        seen: mutable darray[i64] = []
        table <- walk(table, names, seen, true)

def record_first[@table](table: mutable Table& @table, names: darray[sview @table]&) -> void:
    can Memory.Allocate, Abort.Panic:
        table.names.push(names[0])

def count_names[@table](table: mutable Table& @table, names: darray[sview @table]&) -> void:
    table.depth <- table.depth + names.count.i64()

def keep_names[@table](table: mutable Table& @table, names: mutable darray[sview @table] &@table) -> void:
    table.kept <- names[0:1]

def walk[@table](table: mutable Table& @table, names: mutable darray[sview @table]&, seen: mutable darray[i64]&, leaf: bool) -> void:
    can Memory.Allocate, Abort.Panic:
        table <- resolve(table, "main") if seen.count > 8
` + walk + `

def main() -> i32:
    return 0
`
}

func TestStoreScanConditionalThreadStoresOnlyWhatItsCallsStore(t *testing.T) {
	for name, walk := range map[string]string{
		"statements": `        if leaf:
            table <- record_first(table, names)
        else:
            table <- count_names(table, names)`,
		"block": `        table <- |table|
            if leaf:
                record_first(table, names)
            else:
                count_names(table, names)`,
		"several captures": `        table <- |table, seen|
            if leaf:
                seen.push(1)
                record_first(table, names)
            else:
                count_names(table, names)`,
		"ternary": `        table <- record_first(table, names) if leaf else count_names(table, names)`,
		"nested": `        table <- |table|
            if leaf:
                record_first(table, names)
            elif names.count > 4:
                count_names(table, names)
            else:
                record_first(table, names)`,
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, name+".elisa", conditionalThreadStoreSource(walk))
			if errors := result.Errors(); len(errors) != 0 {
				t.Fatalf("threaded conditional was refused:\n%s", strings.Join(errors, "\n"))
			}
		})
	}
}

// An arm that keeps a view of the local's own storage is still refused.
func TestStoreScanConditionalThreadRefusesAnArmThatKeepsTheLocal(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "kept.elisa", conditionalThreadStoreSource(`        table <- |table|
            if leaf:
                keep_names(table, names)
            else:
                count_names(table, names)`))
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, storeScanCallStore) {
		t.Fatalf("a stored view of the local was accepted:\n%s", all)
	}
}
