package semantic

import "elisacore/src/ast"

// Saved rows retain the original five shallow slice headers, keyed exactly as
// the prior per-scope map. One frame belongs to each simultaneously active row
// scope. Frames never escape the invocation-local ordered inventory context.
type retainedPermissionSnapshotFrame struct {
	saved map[*FuncType]permissionRowSnapshot
}

func (inventory *retainedPermissionInventory) acquirePermissionSnapshots() *retainedPermissionSnapshotFrame {
	if inventory == nil {
		// Compatibility entry points without an explicit update context retain a
		// private one-shot frame. It must not borrow any other scope's buffer.
		return &retainedPermissionSnapshotFrame{saved: make(map[*FuncType]permissionRowSnapshot)}
	}
	depth := inventory.snapshotDepth
	if depth == len(inventory.snapshots) {
		inventory.snapshots = append(inventory.snapshots, &retainedPermissionSnapshotFrame{saved: make(map[*FuncType]permissionRowSnapshot)})
	}
	frame := inventory.snapshots[depth]
	if len(frame.saved) != 0 {
		panic("permission snapshot frame was not released")
	}
	inventory.snapshotDepth++
	return frame
}

func (inventory *retainedPermissionInventory) releasePermissionSnapshots(frame *retainedPermissionSnapshotFrame) {
	if inventory != nil {
		depth := inventory.snapshotDepth - 1
		if depth < 0 || inventory.snapshots[depth] != frame {
			panic("permission snapshot scopes released out of order")
		}
		inventory.snapshotDepth = depth
	}
	// Defer this even across panic/Goexit: references to FuncTypes and old slice
	// backings must not survive in idle scratch frames. This is buffer cleanup,
	// not a change to prior normal-return-only semantic row restoration.
	clear(frame.saved)
}

// withDeclaredRowsAcrossSummaryCallers runs body, the re-analysis of an update's summary
// callers, with the declaration-phase row held in every function whose body this update
// has not run. Each caller's own scope (withInitialRowsForSummaryCallerUsingInventory)
// installs exactly those rows before its body and puts the previous rows back after it.
// Holding them across the callers leaves each scope only the rows of edited and
// re-analyzed functions to swap, and a row a body wrote into another function, which the
// scope replaces with the declaration row again. The held rows return when body ends,
// except the row of a function body re-analyzed in between: that body wrote the row the
// function keeps.
func (p *retainedPermissions) withDeclaredRowsAcrossSummaryCallers(a *Analyzer, inventory *retainedPermissionInventory, body func()) {
	if p.initial == nil || inventory == nil {
		body()
		return
	}
	ranTypes := func() map[*FuncType]bool {
		types := map[*FuncType]bool{}
		for _, ran := range []map[*ast.FuncDecl]bool{p.bodyEdited, p.summaryReanalyzed} {
			for fn, marked := range ran {
				if symbol := a.funcDeclSymbols[fn]; marked && symbol != nil {
					if ft, _ := symbol.Type.(*FuncType); ft != nil {
						types[ft] = true
					}
				}
			}
		}
		return types
	}
	frame := inventory.acquirePermissionSnapshots()
	defer inventory.releasePermissionSnapshots(frame)
	held := frame.saved
	alreadyRan := ranTypes()
	for _, sd := range inventory.functions {
		ft := permissionDeclType(a, sd)
		if ft == nil || alreadyRan[ft] {
			continue
		}
		start, known := p.declared[ft]
		if !known {
			start, known = p.initial[ft]
		}
		if !known || start.identical(ft) {
			continue
		}
		held[ft] = snapshotPermissionRow(ft)
		start.restore(ft)
	}
	body()
	ran := ranTypes()
	for ft, row := range held {
		if !ran[ft] {
			row.restore(ft)
		}
	}
}
