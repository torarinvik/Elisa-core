package semantic

import (
	"fmt"
	"strconv"

	"elisacore/src/ast"
)

// Arena-reference locals as region owners.
//
// A local `alloc: mutable Arena& = &arena` names an arena that values can be
// allocated from (`xs: darray[i64] @alloc = [..]`). Those values live in the
// arena's storage, so anything that may reset the arena frees them. Any callee
// handed the arena as a `mutable Arena&` may reset it — including an opaque
// extern whose body the checker cannot see:
//
//     alloc: mutable Arena& = &arena
//     xs: mutable darray[i64] @alloc = [65]
//     opaque_reset(alloc)          # may reset the arena
//     return xs[0]                 # rejected: xs's storage may have been freed
//
// Each arena-reference local is an owner symbol for the provenance map. A local
// initialized from another arena reference (`alias: mutable Arena& = alloc`)
// shares that local's owner, so a reset through the alias invalidates values
// allocated through either name. The owner is never a lexical region: it has no
// declaration scope, so return-escape checks, which judge lexical regions, do not
// change.

// isMutableArenaReferenceType reports `mutable Arena&`.
func isMutableArenaReferenceType(t Type) bool {
	ref, ok := t.(*RefType)
	if !ok || ref == nil || !ref.Mutable {
		return false
	}
	named, ok := ref.Elem.(*StructType)
	return ok && named != nil && named.Name == "Arena"
}

// recordArenaReferenceOwner registers a local of type `mutable Arena&`. Its owner is
// the owner of the arena reference it was initialized from, else itself.
func (a *Analyzer) recordArenaReferenceOwner(sym *Symbol, value ast.Expr) {
	if a == nil || sym == nil || sym.Kind != SymbolLocal || !isMutableArenaReferenceType(sym.Type) {
		return
	}
	if a.arenaReferenceOwners == nil {
		a.arenaReferenceOwners = map[*Symbol]*Symbol{}
	}
	owner := sym
	if source := a.arenaReferenceOwnerOfExpr(value); source != nil {
		owner = source
	}
	a.arenaReferenceOwners[sym] = owner
}

// arenaReferenceOwnerOfExpr returns the owner of a bare arena-reference local.
func (a *Analyzer) arenaReferenceOwnerOfExpr(expr ast.Expr) *Symbol {
	if a == nil || a.arenaReferenceOwners == nil || a.currentScope == nil {
		return nil
	}
	ident, ok := stripParenExpr(expr).(*ast.Ident)
	if !ok || ident == nil {
		return nil
	}
	sym, found := a.currentScope.Lookup(ident.Name)
	if !found || sym == nil {
		return nil
	}
	return a.arenaReferenceOwners[sym]
}

// arenaReferenceRegionDependency is the provenance of a value declared `@name` when
// `name` is an arena-reference local.
func (a *Analyzer) arenaReferenceRegionDependency(name string) (regionRefState, bool) {
	owner := a.arenaReferenceOwnerOfExpr(&ast.Ident{Name: name})
	if owner == nil {
		return regionRefState{}, false
	}
	return regionRefStateFromDependency(owner, 0), true
}

// invalidateArenaReferenceArguments treats every arena-reference local passed to a
// `mutable Arena&` parameter as possibly reset by the callee.
func (a *Analyzer) invalidateArenaReferenceArguments(ft *FuncType, args []ast.Expr) {
	if a == nil || ft == nil || a.arenaReferenceOwners == nil || a.currentRegionRefs == nil {
		return
	}
	for index, argument := range args {
		if index >= len(ft.Params) || !isMutableArenaReferenceType(ft.Params[index]) {
			continue
		}
		owner := a.arenaReferenceOwnerOfExpr(argument)
		if owner == nil {
			continue
		}
		reason := fmt.Sprintf("call to %s, which may reset arena %q", strconv.Quote(ft.Name), owner.Name)
		a.invalidateRegionRefs(owner, func(regionDependencyState) bool { return true }, reason)
	}
}
