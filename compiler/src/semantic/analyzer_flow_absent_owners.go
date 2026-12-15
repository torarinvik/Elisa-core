package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A place of type `T?` whose T must be consumed owes that value until it is moved, bound by
// `if place is value:`, or known to hold nothing:
//
//	held: Token? = next()
//	if held is token:        # `token` owns the value now
//	    spend(move token)
//	# held is null here: nothing is owed
//
// The debt is settled per path, where a condition or a stored null says the place is empty.

// settleAbsentOwners settles the optional places that are null when cond is truthy, and hands
// those it binds to their binder.
func (a *Analyzer) settleAbsentOwners(cond ast.Expr, truthy bool) {
	switch n := cond.(type) {
	case *ast.ParenExpr:
		a.settleAbsentOwners(n.Inner, truthy)
	case *ast.UnaryExpr:
		if n.Op == lexer.TOKEN_NOT {
			a.settleAbsentOwners(n.Operand, !truthy)
		}
	case *ast.BinaryExpr:
		switch {
		case n.Op == lexer.TOKEN_AND && truthy, n.Op == lexer.TOKEN_OR && !truthy:
			a.settleAbsentOwners(n.Left, truthy)
			a.settleAbsentOwners(n.Right, truthy)
		case n.Op == lexer.TOKEN_EQEQ, n.Op == lexer.TOKEN_BANGEQ:
			if place, present, ok := refinedExprNullState(n, truthy); ok && !present {
				a.settleAbsentOwner(place)
			}
		}
	case *ast.OptionalBindExpr:
		if _, moves := explicitMoveOperand(n.Value); moves || !a.rootMayHoldMustConsume(n.Value) {
			return // consumeMovesOfCondition answers for a move.
		}
		if !truthy {
			a.settleAbsentOwner(n.Value)
			return
		}
		if key, ok := a.lookupAffineValueKey(n.Value); ok && a.currentAffineValues[key].ConsumedBy == "" {
			a.recordAffineConsumption(key, "bind to "+strconvQuote(n.Name))
			state := a.currentAffineValues[key]
			state.MovedBy = n.Value
			a.currentAffineValues[key] = state
		}
	}
}

func (a *Analyzer) settleAbsentOwner(place ast.Expr) {
	if !a.rootMayHoldMustConsume(place) {
		return
	}
	if key, ok := a.lookupAffineValueKey(place); ok {
		a.clearLiveProtocolTracking(key)
	}
}

// settleAbsentOwnersAfterLoop settles the places that are null when a loop's condition is
// false, except those that a `break` leaves the loop with.
func (a *Analyzer) settleAbsentOwnersAfterLoop(cond ast.Expr, broken map[affineValueKey]affineValueState) {
	before := a.cloneAffineValueStates()
	a.settleAbsentOwners(cond, false)
	for key, state := range broken {
		if state.LiveProtocolType != nil && before[key].LiveProtocolType != nil {
			a.currentAffineValues[key] = before[key]
		}
	}
}

// settleStoredAbsence settles what the value just stored at key leaves empty: all of it for
// `null`, and for a literal the fields it gives as null or the payloads of other variants.
func (a *Analyzer) settleStoredAbsence(key affineValueKey, value ast.Expr, stored Type) {
	if value == nil || isZeroedInitializer(value) {
		a.clearLiveProtocolTracking(key) // Nothing is stored before the first assignment.
		return
	}
	switch n := value.(type) {
	case *ast.ParenExpr:
		a.settleStoredAbsence(key, n.Inner, stored)
		return
	case *ast.NullLit:
		a.clearLiveProtocolTracking(key)
		return
	case *ast.StructLitExpr:
		for i, argument := range n.Args {
			if i < len(n.ArgNames) && n.ArgNames[i] != "" {
				a.settleStoredAbsence(fieldOwnerKey(key, n.ArgNames[i]), argument, a.storedFields(stored)[n.ArgNames[i]])
			}
		}
		return
	case *ast.TupleExpr:
		if tuple, ok := StripAggregateStateType(stored).(*TupleType); ok && len(tuple.Fields) == len(n.Elems) {
			for i, field := range tuple.Fields {
				a.settleStoredAbsence(fieldOwnerKey(key, field.Name), n.Elems[i], field.Type)
			}
		}
		return
	}
	enumType, ok := stored.(*EnumType)
	if !ok {
		return
	}
	constructor := value
	if call, isCall := value.(*ast.CallExpr); isCall {
		constructor = call.Func
	}
	if constructed, variant, ok := a.resolveEnumVariantIsTarget(constructor); ok && constructed == enumType && variant != nil {
		active := a.affineEnumVariantLivePaths(enumType, variant)
		for path := range a.protocolLiveLeafPaths(enumType, "", map[string]bool{}) {
			if _, present := active[path]; !present {
				a.clearLiveProtocolTracking(fieldOwnerKey(key, path))
			}
		}
	}
}

func fieldOwnerKey(whole affineValueKey, field string) affineValueKey {
	return affineValueKey{Root: whole.Root, Path: joinAffinePath(whole.Path, field)}
}

// reportOverwrittenOwner refuses storing into target while it still owes a value, which the
// store would drop.
func (a *Analyzer) reportOverwrittenOwner(target ast.Expr) {
	if !a.rootMayHoldMustConsume(target) {
		return
	}
	key, ok := a.lookupAffineValueKey(target)
	if !ok {
		return
	}
	for owed, state := range a.currentAffineValues {
		if owed.Root == key.Root && affinePathContains(key.Path, owed.Path) && state.LiveProtocolType != nil {
			a.errorf(target.Pos(), "%s %q must be consumed before it is overwritten", a.protocolLeakDescription(state.LiveProtocolType), affineValueDisplayName(target))
			return
		}
	}
}

// reportDiscardedOwner refuses a call as a statement when nothing takes the value it returns,
// which must be consumed.
func (a *Analyzer) reportDiscardedOwner(stmt *ast.ExprStmt, result Type) {
	if _, call := stmt.Expr.(*ast.CallExpr); !call || !a.containsAffineHandleValues(result, map[string]bool{}) {
		return
	}
	for _, owed := range a.protocolLiveLeafPaths(result, "", map[string]bool{}) {
		a.errorf(stmt.Pos(), "%s returned by this call must be consumed; bind it to a name", a.protocolLeakDescription(owed))
		return
	}
}
