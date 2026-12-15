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

// placeType is the type of place, whose key is known. Analyzing a place counts as reading
// it, which would refuse a tuple with a part moved out, so a tuple's type comes from its key.
// Any other type does not: a check may have narrowed it, and the key of `items[0]` is that
// of `items`.
func (a *Analyzer) placeType(place ast.Expr, key affineValueKey) Type {
	if typ := a.exprType(place); typ != nil {
		return typ
	}
	typ := a.ownedTypeAt(key)
	if _, tuple := StripAggregateStateType(typ).(*TupleType); tuple {
		return typ
	}
	return a.analyzeExpr(place)
}

func (a *Analyzer) mustConsumeFields(typ Type) map[string]Type {
	fields := a.storedFields(typ)
	maps.DeleteFunc(fields, func(_ string, field Type) bool {
		return !a.containsAffineHandleValues(field, map[string]bool{})
	})
	return fields
}

// storedFields are the types of the fields of a struct or tuple, with the type arguments of
// a generic struct.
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
	if tuple, ok := StripAggregateStateType(base).(*TupleType); ok {
		for _, field := range tuple.Fields {
			fields[field.Name] = field.Type
		}
	}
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
	if !isPlaceWithin(expr, a.writtenTarget) && expr != a.projectedFrom {
		state, consumed := a.lookupAffineValueStateForKey(key)
		return state, consumed && !isPlaceWithin(expr, state.MovedBy)
	}
	for path := key.Path; ; path = path[:max(strings.LastIndexByte(path, '.'), 0)] {
		filled := path == key.Path && expr == a.writtenTarget
		state := a.currentAffineValues[affineValueKey{Root: key.Root, Path: path}]
		if state.ConsumedBy != "" && !filled && !isPlaceWithin(expr, state.MovedBy) {
			return state, true
		}
		if path == "" {
			return affineValueState{}, false
		}
	}
}

// analyzeProjectedObject analyzes the value that a field or a constant tuple index is read
// from. Where it holds that field itself, only the field and what holds it are read.
func (a *Analyzer) analyzeProjectedObject(object ast.Expr, field string) Type {
	enclosing := a.projectedFrom
	a.projectedFrom = nil
	if !a.rootMayHoldMustConsume(object) {
		defer func() { a.projectedFrom = enclosing }()
		return a.analyzeExpr(object)
	}
	if key, ok := a.lookupAffineValueKey(object); ok && field != "" {
		if _, stored := a.storedFields(a.ownedTypeAt(key))[field]; stored {
			a.projectedFrom = object
		}
	}
	defer func() { a.projectedFrom = enclosing }()
	return a.analyzeExpr(object)
}

// rootMayHoldMustConsume reports whether the binding that place is part of can hold a value
// that must be consumed. It analyzes nothing, so it can be asked before place is read.
func (a *Analyzer) rootMayHoldMustConsume(place ast.Expr) bool {
	for {
		switch n := place.(type) {
		case *ast.ParenExpr:
			place = n.Inner
		case *ast.FieldExpr:
			place = n.Object
		case *ast.IndexExpr:
			place = n.Object
		case *ast.Ident:
			if a.currentScope == nil {
				return false
			}
			symbol, found := a.currentScope.Lookup(n.Name)
			return found && symbol.Type != nil && a.containsAffineHandleValues(symbol.Type, map[string]bool{})
		default:
			return false
		}
	}
}

// constantIndexField names the tuple field that expr reads, or nothing.
func (a *Analyzer) constantIndexField(expr *ast.IndexExpr) string {
	if expr.Fallback != nil || !a.rootMayHoldMustConsume(expr.Object) {
		return ""
	}
	key, ok := a.lookupAffineValueKey(expr.Object)
	if !ok {
		return ""
	}
	field, _ := a.tupleFieldAtIndex(a.ownedTypeAt(key), expr.Index)
	return field.Name
}

// reportConsumedTupleFieldUse refuses `pair[0]` after its value has been moved.
func (a *Analyzer) reportConsumedTupleFieldUse(expr *ast.IndexExpr, fieldType Type) {
	if !a.containsAffineHandleValues(fieldType, map[string]bool{}) {
		return
	}
	if state, consumed := a.consumedAffineUse(expr); consumed {
		a.errorf(expr.Pos(), consumedFactUseMessage(affineHandleKind(fieldType), affineValueDisplayName(expr), state.ConsumedBy))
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
		case *ast.IndexExpr:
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
