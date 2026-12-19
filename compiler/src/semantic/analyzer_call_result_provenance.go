package semantic

import (
	"elisacore/src/ast"
	"maps"
	"slices"
)

// regionRefStateForCall is what a call's result holds: what its callee's summary says it takes
// from the arguments and, for a call through a closure, anything the closure captured.
func (a *Analyzer) regionRefStateForCall(n *ast.CallExpr) (regionRefState, bool) {
	state, ok := a.regionRefStateForCallee(n)
	// A region-polymorphic call builds its result in the local region it is handed; the result
	// dies with that region, whatever type it has.
	if built, found := a.regionPolyCallBuiltState(n); found {
		if !ok || !hasRegionProvenance(state) {
			state, ok = built, true
		} else {
			state, ok = mergeRegionRefStates(state, built)
		}
	}
	captured, capturedOK := a.closureCaptureState(n)
	if !capturedOK {
		return state, ok
	}
	if !ok || !hasRegionProvenance(state) {
		return captured, true
	}
	return mergeRegionRefStates(state, captured)
}

// closureCaptureState is what a closure called through a literal, a local name, a parameter or
// a struct field captured, when the call's result can hold any of it.
func (a *Analyzer) closureCaptureState(n *ast.CallExpr) (regionRefState, bool) {
	callee := stripParenExpr(n.Func)
	var path []string
	switch c := callee.(type) {
	case *ast.LambdaExpr:
	case *ast.Ident:
		if a.currentScope == nil {
			return regionRefState{}, false
		}
		sym, found := a.currentScope.Lookup(c.Name)
		if !found || sym == nil || (sym.Kind != SymbolLocal && sym.Kind != SymbolParam) {
			return regionRefState{}, false
		}
	case *ast.FieldExpr:
		if !a.isFunctionFieldOf(c.Object, c.Field) {
			return regionRefState{}, false
		}
		callee, path = c.Object, []string{c.Field}
	default:
		return regionRefState{}, false
	}
	if resultType := a.exprType(n); resultType == nil || !a.typeCanContainRegionRefs(resultType, map[string]bool{}) {
		return regionRefState{}, false
	}
	state, ok := a.regionRefStateForExpr(callee)
	if !ok || !hasRegionProvenance(state) {
		return regionRefState{}, false
	}
	if state = projectExaminedRegionState(state, path); !hasRegionProvenance(state) {
		return regionRefState{}, false
	}
	return state, true
}

// isFunctionFieldOf reports whether field names a function-typed field of object's struct, not
// a method called on object.
func (a *Analyzer) isFunctionFieldOf(object ast.Expr, field string) bool {
	fields, ok := a.resolvedStructFields(stripRefForBounds(a.exprType(object)))
	if !ok {
		return false
	}
	for _, candidate := range fields {
		if candidate.Name == field {
			_, function := StripAggregateStateType(candidate.Type).(*FuncType)
			return function
		}
	}
	return false
}

// regionRefStateForCallee is what a call's result takes from its arguments, as its callee's
// summary or the call's own form says.
func (a *Analyzer) regionRefStateForCallee(n *ast.CallExpr) (regionRefState, bool) {
	// docs/128 §8: a bare constructor of a declared program-lived store builds its node
	// there; the handle depends on no local region.
	if fieldExpr, isField := n.Func.(*ast.FieldExpr); isField {
		if enumType, _, ok := a.enumConstructorInfoFromFieldExpr(fieldExpr); ok && enumType != nil && enumType.DeclaredStoreRegion() != "" {
			return regionRefState{}, true
		}
	}
	if region := a.declaredCallReturnRegions[n]; region != "" {
		if owner, state := a.lookupRegionState(region); owner != nil && !state.Destroyed {
			return regionRefStateFromDependency(owner, state.Generation), true
		}
	}

	// `old(expr)` in an `ensure` clause is a pseudo-call (the entry-time value of expr), not a real
	// callee — its provenance is that of the captured expression. Resolve it directly so we never
	// analyze the `old` identifier as a function (which has no binding → "undefined identifier old").
	if a.inEnsureContext && ast.IsOldCall(n) && len(n.Args) == 1 {
		return a.regionRefStateForExpr(n.Args[0])
	}
	// A borrowed protocol stores its receiver's address even when the
	// concrete record itself has no reference fields.
	if _, dynamic := ast.DynamicProtocol(callIdentName(n)); dynamic && len(n.Args) == 1 {
		if _, moved := n.Args[0].(*ast.MoveExpr); !moved || dynamicRegionReceiver(n.Args[0]) {
			return a.regionRefStateForExpr(n.Args[0])
		}
	}
	if state, ok := a.regionRefStateForProofCarryingViewCall(n); ok {
		return state, true
	}
	if freezeStoreArg, ok := a.freezeStoreArg(n); ok {
		return a.regionRefStateForExpr(freezeStoreArg)
	}
	if _, ok := a.packedStoreConstructorCall(n); ok {
		return regionRefState{}, false
	}
	if enumType, variant, ok := a.enumConstructorCall(n); ok && enumType != nil && variant != nil {
		states := make([]regionRefState, 0, len(n.Args))
		fieldStates := map[string]regionRefState{}
		if enumType.Packed {
			orderedArgs, commonArgs, ok := a.resolvePackedEnumConstructorArgs(n, enumType, variant)
			if !ok {
				return regionRefState{}, false
			}
			for i := 0; i < len(orderedArgs) && i < len(variant.Payload); i++ {
				state, ok := a.regionRefStateForExpr(orderedArgs[i])
				if !ok || !hasRegionProvenance(state) {
					continue
				}
				states = append(states, state)
				fieldStates[moveBindVariantFieldKey(variant, i)] = state
			}
			for _, name := range slices.Sorted(maps.Keys(commonArgs)) { // map: sort so the merged provenance is stable
				arg := commonArgs[name]
				state, ok := a.regionRefStateForExpr(arg)
				if !ok || !hasRegionProvenance(state) {
					continue
				}
				states = append(states, state)
				fieldStates[name] = state
			}
		} else {
			orderedArgs, ok := a.resolveEnumConstructorArgs(n, enumType, variant)
			if !ok {
				return regionRefState{}, false
			}
			for _, arg := range orderedArgs {
				if state, ok := a.regionRefStateForExpr(arg); ok && hasRegionProvenance(state) {
					states = append(states, state)
				}
			}
			for i := 0; i < len(orderedArgs) && i < len(variant.Payload); i++ {
				if state, ok := a.regionRefStateForExpr(orderedArgs[i]); ok && hasRegionProvenance(state) {
					fieldStates[moveBindVariantFieldKey(variant, i)] = state
				}
			}
		}
		return mergeRegionRefStatesWithExplicitFields(states, fieldStates)
	}
	if a.isCompilerBuiltinHelperCall(n, "transition") && len(n.Args) == 1 {
		return a.regionRefStateForExpr(n.Args[0])
	}
	if state, ok := a.regionRefStateForThreadHandleCall(n); ok {
		return state, true
	}
	fnType, _ := a.exprType(n.Func).(*FuncType)
	if fnType == nil && len(n.Args) == 1 && a.isTypeConstructorCall(n) {
		return a.regionRefStateForExpr(n.Args[0])
	}
	if fnType == nil {
		if analyzed := a.analyzeExpr(n.Func); analyzed != nil {
			fnType, _ = analyzed.(*FuncType)
		}
	}
	fnType = a.privateFuncType(nil, fnType)
	if fnType != nil {
		if !fnType.ReturnProvenanceKnown {
			if a.suppressLazyFuncSummaryInference {
				return regionRefState{}, false
			}
			a.inferFuncReturnProvenanceForExpr(n.Func, fnType)
		}
		if fnType.ReturnProvenanceKnown {
			if state, ok := a.instantiateReturnProvenance(fnType.ReturnProvenance, n.Args); ok && hasRegionProvenance(state) {
				return state, true
			}
			// A generic callee's summary is computed over its template (`id[T](x: T) -> T`
			// carries nothing for a type parameter); fall through to the syntactic origins.
			if state, ok := a.regionRefStateForCallOrigins(n); ok {
				return state, true
			}
			return a.instantiateReturnProvenance(fnType.ReturnProvenance, n.Args)
		}
	}
	if state, ok := a.regionRefStateForCallOrigins(n); ok {
		return state, true
	}
	if state, ok := a.regionRefStateForThreadHandleCall(n); ok {
		return state, true
	}
	// A call may have a concrete region directly on its result type even when
	// it has no inferred return-provenance summary (notably built-in view
	// constructors such as darray.as_sview). Preserve that dependency when
	// the result is assigned into an existing, region-less binding.
	if state, ok := a.containerRegionDependency(a.exprType(n)); ok {
		return state, true
	}
	// `buf.as_sview()` / `buf.as_cstr()` borrow the receiver's buffer. A region-less
	// receiver (a parameter) stamps no region on the result type; carry the receiver's
	// own provenance instead.
	if builtin, ok := a.exprType(n.Func).(*FuncType); ok && builtin != nil && (builtin.Name == "darray.sview" || builtin.Name == "darray.cstr") {
		if field, ok := n.Func.(*ast.FieldExpr); ok && field != nil {
			if state, ok := a.regionRefStateForExpr(field.Object); ok && hasRegionProvenance(state) {
				return state, true
			}
			if state, ok := a.containerRegionDependency(a.exprType(field.Object)); ok {
				return state, true
			}
			return a.paramRootRegionDependency(field.Object)
		}
	}
	return regionRefState{}, false
}

// regionPolyCallBuiltState is the dependency of a region-polymorphic call's result on the live
// local region the call was handed to build it in.
func (a *Analyzer) regionPolyCallBuiltState(n *ast.CallExpr) (regionRefState, bool) {
	if region := a.regionPolyCallLocalRegion(n); region != "" {
		owner, state := a.lookupRegionState(region)
		if owner == nil || state.Destroyed {
			return regionRefState{}, false
		}
		// Only a region the user declared here: an inferred region may adopt the caller's.
		if declared, ok := owner.Node.(*ast.RegionStmt); ok && declared != nil && !declared.Lazy && !a.isCompilerGeneratedAutoRegion(region) {
			return regionRefStateFromDependency(owner, state.Generation), true
		}
	}
	return regionRefState{}, false
}

// regionPolyCallLocalRegion names the region a region-polymorphic call that returns region
// storage was handed for its result, or "".
func (a *Analyzer) regionPolyCallLocalRegion(n *ast.CallExpr) string {
	ft := a.regionPolyCalleeFuncType(n)
	resultType := a.exprType(n)
	// A result whose type names its region lives there, not in the region the call is handed.
	if ft == nil || !ft.RegionPolymorphic || !a.regionPolyReturnsCallerArena[ft] || !typeCarriesRegionStorage(resultType) || containerOrEntryRegion(resultType) != "" {
		return ""
	}
	if len(n.ResolvedImplicitArgs) != len(ft.ImplicitParamNames) {
		return ""
	}
	for index, name := range ft.ImplicitParamNames {
		if name != regionPolymorphicImplicitParamName {
			continue
		}
		if region, ok := stripParenExpr(n.ResolvedImplicitArgs[index]).(*ast.Ident); ok && region != nil {
			return region.Name
		}
	}
	return ""
}
