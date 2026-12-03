package semantic

import (
	"fmt"
	"reflect"
	"testing"

	"elisacore/src/ast"
)

// Holding the declaration-phase rows across an update's summary callers must show every
// caller's body the rows its own scope would have installed, and leave every row as the
// per-caller scopes leave it. The oracle is the per-caller scope alone.
func TestPermissionRowsHeldAcrossSummaryCallersMatchPerCallerScopes(t *testing.T) {
	const functionCount = 8
	funcs := make([]*ast.FuncDecl, functionCount)
	types := make([]*FuncType, functionCount)
	for i := range funcs {
		funcs[i] = &ast.FuncDecl{Name: fmt.Sprintf("fn%d", i)}
		types[i] = &FuncType{Name: fmt.Sprintf("type%d", i)}
	}
	// fn5 shares fn0's type, fn6 has a symbol without a function type, fn7 has no symbol.
	bindings := map[*ast.FuncDecl]*FuncType{funcs[0]: types[0], funcs[1]: types[1], funcs[2]: types[2], funcs[3]: types[3], funcs[4]: types[4], funcs[5]: types[0], funcs[6]: nil}
	var declarations []scopedDecl
	for _, fn := range funcs {
		declarations = append(declarations, scopedDecl{Decl: fn})
	}
	a := &Analyzer{funcDeclSymbols: map[*ast.FuncDecl]*Symbol{}}
	for fn, ft := range bindings {
		a.funcDeclSymbols[fn] = &Symbol{Type: ft}
	}
	initial, declared, live := map[*FuncType]permissionRowSnapshot{}, map[*FuncType]permissionRowSnapshot{}, map[*FuncType]permissionRowSnapshot{}
	for i, ft := range types[:5] {
		initial[ft] = inventoryTestRow(fmt.Sprintf("initial%d", i))
		declared[ft] = inventoryTestRow(fmt.Sprintf("declared%d", i))
		live[ft] = initial[ft] // the update's outer scope shows initial rows
	}
	delete(declared, types[2])          // only an initial row is known: it is already in place
	live[types[4]] = declared[types[4]] // already shows its declaration row
	live[types[0]] = inventoryTestRow("edited0")
	live[types[5]] = inventoryTestRow("unknown5") // no recorded row: no scope may touch it
	writes := make([]permissionRowSnapshot, 16)
	for i := range writes {
		writes[i] = inventoryTestRow(fmt.Sprintf("write%d", i))
	}
	inventory := newRetainedPermissionInventory(declarations)
	run := func(held bool) []permissionRowSnapshot {
		p := &retainedPermissions{initial: initial, declared: declared, bodyEdited: map[*ast.FuncDecl]bool{funcs[0]: true}, summaryReanalyzed: map[*ast.FuncDecl]bool{}}
		for ft, row := range live {
			row.restore(ft)
		}
		var trace []permissionRowSnapshot
		observe := func() {
			for _, ft := range types {
				trace = append(trace, snapshotPermissionRow(ft))
			}
		}
		callers := func() {
			written := 0
			for round := 0; round < 2; round++ {
				for _, member := range []int{1, 3, 4} {
					p.summaryReanalyzed[funcs[member]] = true
					ran := p.withInitialRowsForSummaryCallerUsingInventory(a, declarations, inventory, funcs[member], func() {
						observe()
						writes[written].restore(types[member]) // the body's own row
						written++
						if member == 3 {
							// A body that writes rows of other functions: one whose
							// declaration row is held, one whose body already ran, and
							// one no scope has a row for.
							writes[written].restore(types[2])
							writes[written+1].restore(types[0])
							writes[written+2].restore(types[5])
							written += 3
						}
						observe()
					})
					if !ran {
						t.Fatalf("caller fn%d is missing from the inventory", member)
					}
				}
			}
		}
		if held {
			p.withDeclaredRowsAcrossSummaryCallers(a, inventory, callers)
		} else {
			callers()
		}
		observe()
		return trace
	}
	perCaller, held := run(false), run(true)
	if len(perCaller) != len(held) {
		t.Fatalf("observed %d rows per caller scope and %d with held rows", len(perCaller), len(held))
	}
	for i := range perCaller {
		row := &FuncType{}
		held[i].restore(row)
		if !perCaller[i].identical(row) || !reflect.DeepEqual(perCaller[i], held[i]) {
			t.Fatalf("observation %d (type%d) differs: per caller %v, held %v", i, i%functionCount, perCaller[i], held[i])
		}
	}
}
