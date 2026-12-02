package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A nursery joins its workers when its block ends, so a worker may read storage that lives
// outside the block. Until the join that storage is shared with the worker: the nursery body
// must not write it after the submit that hands it over, nor anywhere in a loop of the body
// that submits it, since the loop's next pass runs beside the worker an earlier pass started.
// Each nursery records what its submits borrow and what its body writes; the pairs that
// overlap are reported when the block ends.

// nurseryAccess is one borrow by a submitted worker, or one write by the nursery body.
type nurseryAccess struct {
	sym  *Symbol
	name string
	pos  lexer.Pos
	// loops are the loops of the nursery body around the access.
	loops []nurseryLoop
}

// nurseryLoop identifies a loop by the first statement of its body, and says where that body starts.
type nurseryLoop struct {
	first *ast.Stmt
	start int
}

// nurseryAccesses belongs to one nursery and is shared by every copy of its pool scope.
type nurseryAccesses struct {
	borrows []nurseryAccess
	writes  []nurseryAccess
	// loopDepth is how many loops already enclosed the nursery when it began.
	loopDepth int
}

func (a *Analyzer) newNurseryAccesses() *nurseryAccesses {
	return &nurseryAccesses{loopDepth: len(a.storageViewLoopUseFrames)}
}

// nurseryLoops names the loops of the innermost nursery body that enclose the current point.
func (a *Analyzer) nurseryLoops(accesses *nurseryAccesses) []nurseryLoop {
	var loops []nurseryLoop
	for depth := accesses.loopDepth; depth < len(a.storageViewLoopUseFrames); depth++ {
		if body := a.storageViewLoopUseFrames[depth].body; len(body) > 0 && body[0] != nil {
			loops = append(loops, nurseryLoop{first: &body[0], start: body[0].Pos().Offset})
		}
	}
	return loops
}

// noteNurseryBorrow records that a worker submitted to `pool` reads the storage behind `name`:
// the binding itself, and every backing its view facts name.
func (a *Analyzer) noteNurseryBorrow(pool *poolScopeState, name string, pos lexer.Pos) {
	if pool == nil || pool.Races == nil || a.currentScope == nil {
		return
	}
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym == nil {
		return
	}
	loops := a.nurseryLoops(pool.Races)
	pool.Races.borrows = append(pool.Races.borrows, nurseryAccess{sym: sym, name: name, pos: pos, loops: loops})
	if dep, ok := a.currentStorageViewDeps[sym]; ok {
		a.noteNurseryBackings(pool, dep, pos, loops)
	}
}

// noteNurseryBackings records the backing storage of a submitted view as read by the worker.
func (a *Analyzer) noteNurseryBackings(pool *poolScopeState, dep storageViewDependencyState, pos lexer.Pos, loops []nurseryLoop) {
	for _, source := range append(append([]string(nil), dep.Sources...), dep.ContainerAliases...) {
		if sym, ok := a.currentScope.Lookup(source); ok && sym != nil {
			pool.Races.borrows = append(pool.Races.borrows, nurseryAccess{sym: sym, name: source, pos: pos, loops: loops})
		}
	}
}

// noteNurseryWrite records a write to the binding at the root of `place` in every active nursery.
func (a *Analyzer) noteNurseryWrite(place ast.Expr) {
	if len(a.currentPoolScopes) == 0 || a.currentScope == nil {
		return
	}
	target := stripOptimizationParens(place)
	if addr, ok := target.(*ast.AddrOfExpr); ok {
		target = stripOptimizationParens(addr.Operand)
	}
	if moved, ok := target.(*ast.MoveExpr); ok {
		target = stripOptimizationParens(moved.Operand)
	}
	root := storageViewPlaceRoot(target)
	if root == nil {
		return
	}
	sym, ok := a.currentScope.Lookup(root.Name)
	if !ok || sym == nil {
		return
	}
	for i := range a.currentPoolScopes {
		if races := a.currentPoolScopes[i].Races; races != nil {
			races.writes = append(races.writes, nurseryAccess{sym: sym, name: root.Name, pos: place.Pos(), loops: a.nurseryLoops(races)})
		}
	}
}

// reportNurseryRaces reports each write of the nursery body that a submitted worker may race.
func (a *Analyzer) reportNurseryRaces(accesses *nurseryAccesses) {
	if accesses == nil {
		return
	}
	for _, write := range accesses.writes {
		for _, borrow := range accesses.borrows {
			if write.sym != borrow.sym || !nurseryWriteMeetsBorrow(write, borrow) {
				continue
			}
			a.errorf(write.pos, "%q is read by a worker submitted at line %d until the nursery ends; writing it here races with that worker. Finish the writes before the submit, or after the nursery block", write.name, borrow.pos.Line)
			break
		}
	}
}

// nurseryWriteMeetsBorrow: the write can run while the worker reads, because it follows the
// submit, or shares a loop with it that does not declare the storage afresh on every pass.
func nurseryWriteMeetsBorrow(write, borrow nurseryAccess) bool {
	if write.pos.Offset > borrow.pos.Offset {
		return true
	}
	for _, writeLoop := range write.loops {
		for _, borrowLoop := range borrow.loops {
			if writeLoop.first == borrowLoop.first && !declaredInLoop(write.sym, writeLoop) {
				return true
			}
		}
	}
	return false
}

// declaredInLoop: the binding is declared in the loop's body, so each pass has storage of its own.
func declaredInLoop(sym *Symbol, loop nurseryLoop) bool {
	return sym != nil && sym.Node != nil && sym.Node.Pos().Offset >= loop.start
}
