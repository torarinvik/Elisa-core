package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// yieldedFacts is what a value made in a scope of its own holds: an arm of a conditional, match or
// catch value, or the tail of a value block. The names such a value reads, a pattern's binders or
// the block's locals, are out of scope where the whole value is used, so what it holds is recorded
// while they are in scope and read by the analyses that ask what the whole value holds.
type yieldedFacts struct {
	region    regionRefState
	hasRegion bool
	view      storageViewDependencyState
	hasView   bool
	owner     borrowedOwnerRefState
	hasOwner  bool
}

// recordYieldedFacts records what value holds, read in scope, the scope it was analyzed in.
func (a *Analyzer) recordYieldedFacts(value ast.Expr, scope *Scope) {
	if a == nil || value == nil || scope == nil {
		return
	}
	valueType := a.exprType(value)
	if valueType == nil || IsNeverType(valueType) || isScalarValueType(valueType) {
		return
	}
	outer := a.currentScope
	a.currentScope = scope
	facts := yieldedFacts{}
	facts.region, facts.hasRegion = a.regionRefStateForExpr(value)
	facts.view, facts.hasView = a.storageViewDependencyForExpr(value)
	facts.owner, facts.hasOwner = a.borrowedOwnerRefStateForExpr(value)
	a.currentScope = outer
	if a.yieldedValueFacts == nil {
		a.yieldedValueFacts = map[ast.Expr]yieldedFacts{}
	}
	a.yieldedValueFacts[value] = facts
}

// A specialization sees a frozen base. Copy only rows it reads, preserving
// the isolation of nested maps and capping view slices on the first lookup.
// Locally recorded facts, including empty facts, always take precedence.
func (a *Analyzer) lookupYieldedFacts(value ast.Expr) (yieldedFacts, bool) {
	facts, ok := a.yieldedValueFacts[value]
	if ok || a.exprFactsOverlay == nil {
		return facts, ok
	}
	facts, ok = a.exprFactsOverlay.yielded[value]
	if !ok {
		return yieldedFacts{}, false
	}
	private := deepCloneValue(reflect.ValueOf(facts)).Interface().(yieldedFacts)
	if a.yieldedValueFacts == nil {
		a.yieldedValueFacts = make(map[ast.Expr]yieldedFacts)
	}
	a.yieldedValueFacts[value] = private
	return private, true
}

// yieldedRegionState is the region provenance of a value an arm or block yields: as recorded
// where it was analyzed, or else as read in the current scope.
func (a *Analyzer) yieldedRegionState(value ast.Expr) (regionRefState, bool) {
	if facts, ok := a.lookupYieldedFacts(value); ok {
		if !facts.hasRegion {
			return regionRefState{}, false
		}
		return cloneRegionRefState(facts.region), true
	}
	return a.regionRefStateForExpr(value)
}

// yieldedViewDependency is the storage a value an arm or block yields may view.
func (a *Analyzer) yieldedViewDependency(value ast.Expr) (storageViewDependencyState, bool) {
	if facts, ok := a.lookupYieldedFacts(value); ok {
		return facts.view, facts.hasView
	}
	return a.storageViewDependencyForExpr(value)
}

// yieldedOwnerState is what a value an arm or block yields borrows from an owner.
func (a *Analyzer) yieldedOwnerState(value ast.Expr) (borrowedOwnerRefState, bool) {
	if facts, ok := a.lookupYieldedFacts(value); ok {
		if !facts.hasOwner {
			return borrowedOwnerRefState{}, false
		}
		return cloneBorrowedOwnerRefState(facts.owner), true
	}
	return a.borrowedOwnerRefStateForExpr(value)
}

// valueTails lists the values an expression may yield from scopes of its own: the arms of a
// match or catch value and the tail of a value block. Arms that never yield are left out.
func (a *Analyzer) valueTails(value ast.Expr) []ast.Expr {
	var tails []ast.Expr
	add := func(body []ast.Stmt) {
		if tail := matchArmTailExpr(body); tail != nil && !a.exprDefinitelyNever(tail) {
			tails = append(tails, tail)
		}
	}
	switch n := value.(type) {
	case *ast.MatchExpr:
		for _, arm := range n.Arms {
			add(arm.Body)
		}
	case *ast.CatchExpr:
		add(n.Success.Body)
		for _, arm := range n.Arms {
			add(arm.Body)
		}
	case *ast.ExprBlock:
		if n.Value != nil && !a.exprDefinitelyNever(n.Value) {
			tails = append(tails, n.Value)
		}
	}
	return tails
}

// yieldedRegionStateOfArms merges the region provenance of every value tails may yield.
func (a *Analyzer) yieldedRegionStateOfArms(tails []ast.Expr) (regionRefState, bool) {
	states := make([]regionRefState, 0, len(tails))
	for _, tail := range tails {
		if state, ok := a.yieldedRegionState(tail); ok && hasRegionProvenance(state) {
			states = append(states, state)
		}
	}
	if len(states) == 0 {
		return regionRefState{}, false
	}
	return mergeRegionRefStates(states...)
}

// yieldedViewDependencyOfArms merges the storage every value tails may yield may view.
func (a *Analyzer) yieldedViewDependencyOfArms(tails []ast.Expr) (storageViewDependencyState, bool) {
	var deps []storageViewDependencyState
	for _, tail := range tails {
		if dep, ok := a.yieldedViewDependency(tail); ok {
			deps = append(deps, dep)
		}
	}
	return mergeStorageViewDependencies(deps...)
}

// borrowedOwnerRefStateOfArms is what the value of one of tails borrows from an owner, where every
// one of them borrows: owner borrows meet like the branches of a flow.
func (a *Analyzer) borrowedOwnerRefStateOfArms(tails []ast.Expr) (borrowedOwnerRefState, bool) {
	var merged borrowedOwnerRefState
	for index, tail := range tails {
		state, ok := a.yieldedOwnerState(tail)
		if !ok {
			return borrowedOwnerRefState{}, false
		}
		if index == 0 {
			merged = state
			continue
		}
		if merged, ok = mergeBorrowedOwnerRefState(merged, state); !ok {
			return borrowedOwnerRefState{}, false
		}
	}
	return merged, len(tails) != 0
}
