package semantic

import (
	"maps"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// settleTakenApartOwners ends the obligation of every linear struct around key whose
// must-consume fields have all been moved out. What is left of it can be dropped: it was
// linear for the sake of those fields.
func (a *Analyzer) settleTakenApartOwners(key affineValueKey) {
	for path := key.Path; path != ""; {
		cut := strings.LastIndexByte(path, '.')
		path = path[:max(cut, 0)]
		owner := affineValueKey{Root: key.Root, Path: path}
		if !a.takenApart(owner, a.ownedTypeAt(owner)) {
			return
		}
		if state, tracked := a.currentAffineValues[owner]; tracked {
			state.LiveProtocolType, state.LiveProtocolDescription = nil, ""
			a.currentAffineValues[owner] = state
		}
	}
}

// takenApart reports whether every must-consume field of the struct at key is consumed or
// itself taken apart. A struct without such a field has to be consumed as a whole.
func (a *Analyzer) takenApart(key affineValueKey, typ Type) bool {
	fields := a.mustConsumeFields(typ)
	for name, fieldType := range fields {
		field := affineValueKey{Root: key.Root, Path: joinAffinePath(key.Path, name)}
		if a.currentAffineValues[field].ConsumedBy == "" && !a.takenApart(field, fieldType) {
			return false
		}
	}
	return len(fields) != 0
}

// ownedTypeAt is the type of the field that key names, or nil where its path goes
// through something other than a struct.
func (a *Analyzer) ownedTypeAt(key affineValueKey) Type {
	typ := key.Root.Type
	if key.Path == "" {
		return typ
	}
	for _, name := range strings.Split(key.Path, ".") {
		typ = a.mustConsumeFields(typ)[name]
	}
	return typ
}

func (a *Analyzer) mustConsumeFields(typ Type) map[string]Type {
	fields := a.storedFields(typ)
	maps.DeleteFunc(fields, func(_ string, field Type) bool {
		return !a.containsAffineHandleValues(field, map[string]bool{})
	})
	return fields
}

// storedFields are the types of a struct's fields, with the type arguments of a generic one.
func (a *Analyzer) storedFields(typ Type) map[string]Type {
	base, bindings := typ, map[string]Type{}
	if instance, ok := typ.(*GenericInstanceType); ok {
		base = instance.Base
		if generic, ok := base.(*StructType); ok {
			for i, name := range generic.TypeParams {
				if i < len(instance.Args) {
					bindings[name] = instance.Args[i]
				}
			}
		}
	}
	fields := map[string]Type{}
	if structure, ok := base.(*StructType); ok {
		for name, field := range structure.Fields {
			fields[name] = field.Type
			if len(bindings) != 0 {
				fields[name] = a.substituteType(field.Type, bindings, nil, nil, nil)
			}
		}
	}
	return fields
}

// consumedAffineUse finds the move that makes it an error to read expr. The place an
// assignment writes is not read: it may have been moved out, as long as what holds it
// has not.
func (a *Analyzer) consumedAffineUse(expr ast.Expr) (affineValueState, bool) {
	key, ok := a.lookupAffineValueKey(expr)
	if !ok {
		return affineValueState{}, false
	}
	return a.consumedAffineUseOfKey(expr, key)
}

func (a *Analyzer) consumedAffineUseOfKey(expr ast.Expr, key affineValueKey) (affineValueState, bool) {
	if !isPlaceWithin(expr, a.writtenTarget) {
		state, consumed := a.lookupAffineValueStateForKey(key)
		return state, consumed && !isPlaceWithin(expr, state.MovedBy)
	}
	for path := key.Path; ; path = path[:max(strings.LastIndexByte(path, '.'), 0)] {
		filled := path == key.Path && expr == a.writtenTarget
		if state := a.currentAffineValues[affineValueKey{Root: key.Root, Path: path}]; state.ConsumedBy != "" && !filled {
			return state, true
		}
		if path == "" {
			return affineValueState{}, false
		}
	}
}

// isPlaceWithin reports whether place is target or one of the values target is a field of.
func isPlaceWithin(place, target ast.Expr) bool {
	for target != nil {
		if place == target {
			return true
		}
		switch n := target.(type) {
		case *ast.FieldExpr:
			target = n.Object
		case *ast.ParenExpr:
			target = n.Inner
		default:
			return false
		}
	}
	return false
}

// consumeMovesOfCondition records what testing cond moves whichever way it turns out: the
// value of `move parked is rest`.
func (a *Analyzer) consumeMovesOfCondition(cond ast.Expr) {
	switch n := cond.(type) {
	case *ast.ParenExpr:
		a.consumeMovesOfCondition(n.Inner)
	case *ast.OptionalBindExpr:
		moved, moves := explicitMoveOperand(n.Value)
		if !moves || !a.containsAffineHandleValues(a.exprType(n.Value), map[string]bool{}) {
			return
		}
		key, ok := a.lookupAffineValueKey(moved)
		if ok && a.currentAffineValues[key].ConsumedBy == "" {
			a.recordAffineConsumption(key, "move into "+strconvQuote(n.Name))
			state := a.currentAffineValues[key]
			state.MovedBy = moved
			a.currentAffineValues[key] = state
		}
	case *ast.BinaryExpr:
		if n.Op == lexer.TOKEN_AND || n.Op == lexer.TOKEN_OR {
			a.consumeMovesOfCondition(n.Left) // The right side is not always tested.
		}
	}
}
