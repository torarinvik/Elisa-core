package semantic

import (
	"elisacore/src/ast"
)

func (a *Analyzer) regionRefStateForExpr(expr ast.Expr) (regionRefState, bool) {
	if expr == nil {
		return regionRefState{}, false
	}
	// These wrappers do not change the value's region provenance. Peel them in
	// place instead of recursively re-entering this large dispatcher (CanExpr is
	// common in permission-checked code and dominated allocation samples).
	for {
		switch n := expr.(type) {
		case *ast.CanExpr:
			expr = n.Expr
		case *ast.ParenExpr:
			expr = n.Inner
		case *ast.CastExpr:
			expr = n.Operand
		case *ast.MoveExpr:
			expr = n.Operand
		default:
			goto unwrapped
		}
		if expr == nil {
			return regionRefState{}, false
		}
	}

unwrapped:
	switch n := expr.(type) {
	case *ast.AddrOfExpr:
		if state, ok := a.regionRefStateForBufferAddress(n.Operand); ok {
			return state, true
		}
		// A borrow of a local that owns regions reaches into them: what a callee returns
		// through it is valid while the holder is.
		if holder := a.localRegionHolder(n.Operand); holder != nil {
			return regionRefStateFromDependency(holder, 0), true
		}
		// The address of a program-lived-typed local or field is still function-local
		// storage: the docs/128 program-lived shortcuts below do not apply under `&`.
		a.provenanceAddrOfDepth++
		defer func() { a.provenanceAddrOfDepth-- }()
		return a.regionRefStateForExpr(n.Operand)
	case *ast.Ident:
		if a.currentScope == nil {
			return regionRefState{}, false
		}
		sym, ok := a.currentScope.Lookup(n.Name)
		if !ok {
			return regionRefState{}, false
		}
		// docs/128 §8: a local whose declared type reaches only program-lived bytes depends on
		// no local region or parameter, whatever produced it; its binding was checked against
		// the program region when it was stored.
		if len(a.programRegions) != 0 && a.provenanceAddrOfDepth == 0 && sym != nil && sym.Kind == SymbolLocal && sym.Type != nil && a.typeCanContainRegionRefs(sym.Type, map[string]bool{}) && a.typeIsProgramLivedCached(sym.Type) {
			return regionRefState{}, true
		}
		stateSym := sym
		state, ok := a.currentRegionRefs[sym]
		if (!ok || !hasRegionProvenance(state)) && sym != nil {
			root := symbolAliasRoot(sym)
			if root != nil && root != sym {
				stateSym = root
				state, ok = a.currentRegionRefs[root]
			}
		}
		if !ok {
			return regionRefState{}, false
		}
		state = a.canonicalizeStoredRegionRefBinding(stateSym, state)
		return state, true
	case *ast.AllocExpr:
		if n.AutoRegion {
			// new[auto] depends on the innermost active inferred region exactly like new[region]
			// depends on its named region — so the same return-escape / invalidation checks reject
			// letting the reference outlive that region.
			if enumType, _, ok := a.packedAllocConstructorInfo(n.Value); ok && enumType != nil && enumType.DeclaredStoreRegion() != "" {
				return regionRefState{}, true // docs/128 §8: a program-lived store; no live dependency
			}
			region := a.activeContainerRegionName()
			if region == "" {
				return regionRefState{}, false
			}
			sym, state := a.lookupRegionState(region)
			if sym == nil || state.Destroyed {
				return regionRefState{}, false
			}
			return regionRefStateFromDependency(sym, state.Generation), true
		}
		if n.Owner != nil {
			if ownerType := a.exprType(n.Owner); ownerType != nil {
				if _, ok := ownerType.(*PackedEnumStoreType); ok {
					ownerState, ownerOK := a.regionRefStateForExpr(n.Owner)
					if !ownerOK {
						return regionRefState{}, false
					}
					callExpr, ok := n.Value.(*ast.CallExpr)
					if !ok {
						return ownerState, true
					}
					enumType, variant, ok := a.enumConstructorCall(callExpr)
					if !ok || enumType == nil || variant == nil {
						return ownerState, true
					}
					orderedArgs, _, ok := a.resolvePackedEnumConstructorArgs(callExpr, enumType, variant)
					if !ok {
						return ownerState, true
					}
					fieldStates := map[string]regionRefState{}
					states := []regionRefState{ownerState}
					for i := 0; i < len(orderedArgs) && i < len(variant.Payload); i++ {
						fieldState, ok := a.regionRefStateForExpr(orderedArgs[i])
						if !ok || !hasRegionProvenance(fieldState) {
							continue
						}
						key := moveBindVariantFieldKey(variant, i)
						fieldStates[key] = fieldState
						states = append(states, fieldState)
					}
					return mergeRegionRefStatesWithExplicitFields(states, fieldStates)
				}
			}
			if ownerType := a.analyzeRegionOwnerExpr(n.Owner); ownerType != nil {
				if _, ok := ownerType.(*PackedEnumStoreType); ok {
					return a.regionRefStateForExpr(n.Owner)
				}
			}
		}
		ident, ok := n.Owner.(*ast.Ident)
		if !ok {
			return regionRefState{}, false
		}
		sym, state := a.lookupRegionState(ident.Name)
		if sym == nil || state.Destroyed {
			return regionRefState{}, false
		}
		return regionRefStateFromDependency(sym, state.Generation), true
	case *ast.LambdaExpr:
		// A closure that captures region-dependent values depends on those
		// regions: using the closure after the region is destroyed/reset is a
		// use-after-free. Carry the union of the captures' region provenance so
		// the existing invalidation + use-check (and return-escape check) apply
		// to the closure value itself.
		return a.regionRefStateForLambdaCaptures(n)
	case *ast.StructLitExpr:
		actual := a.exprType(n)
		fields, ok := a.resolvedStructFields(actual)
		if !ok {
			return regionRefState{}, false
		}
		args := n.LoweredArgs()
		var fieldStates map[string]regionRefState
		var unionStates []regionRefState
		for i, field := range fields {
			if i >= len(args) {
				break
			}
			if args[i] == nil {
				continue
			}
			fieldState, ok := a.regionRefStateForExpr(args[i])
			if !ok || !hasRegionProvenance(fieldState) {
				continue
			}
			if fieldStates == nil {
				fieldStates = make(map[string]regionRefState)
				unionStates = make([]regionRefState, 0, len(fields))
			}
			fieldStates[field.Name] = fieldState
			unionStates = append(unionStates, fieldState)
		}
		if len(unionStates) == 0 {
			return regionRefState{}, false
		}
		return mergeRegionRefStatesWithExplicitFields(unionStates, fieldStates)
	case *ast.TupleExpr:
		// A tuple carries its elements' regions exactly like a struct literal carries its fields':
		// `t <- (true, xs[0:2])` out of a region block must not erase the view's region.
		tupleType, _ := a.exprType(n).(*TupleType)
		var fieldStates map[string]regionRefState
		var unionStates []regionRefState
		for i, elem := range n.Elems {
			elemState, ok := a.regionRefStateForExpr(elem)
			if !ok || !hasRegionProvenance(elemState) {
				continue
			}
			if unionStates == nil {
				unionStates = make([]regionRefState, 0, len(n.Elems))
			}
			if tupleType != nil && i < len(tupleType.Fields) && tupleType.Fields[i].Name != "" {
				if fieldStates == nil {
					fieldStates = make(map[string]regionRefState)
				}
				fieldStates[tupleType.Fields[i].Name] = elemState
			}
			unionStates = append(unionStates, elemState)
		}
		if len(unionStates) == 0 {
			return regionRefState{}, false
		}
		if len(fieldStates) == 0 {
			// Elements without names are not told apart: an element's own parts are not the
			// tuple's, so the tuple holds all of them in each element.
			merged, ok := mergeRegionRefStates(unionStates...)
			merged.Fields = nil
			return merged, ok
		}
		return mergeRegionRefStatesWithExplicitFields(unionStates, fieldStates)
	case *ast.RecordUpdateExpr:
		actual := a.exprType(n)
		fields, ok := a.resolvedStructFields(actual)
		if !ok {
			return regionRefState{}, false
		}
		baseState, hasBaseState := a.regionRefStateForExpr(n.Base)
		args := n.LoweredArgs()
		var fieldStates map[string]regionRefState
		var unionStates []regionRefState
		for i, field := range fields {
			var (
				fieldState regionRefState
				hasState   bool
			)
			if i < len(args) && args[i] != nil {
				fieldState, hasState = a.regionRefStateForExpr(args[i])
			} else if hasBaseState {
				fieldState, hasState = projectRegionFieldState(baseState, field.Name)
			}
			if !hasState || !hasRegionProvenance(fieldState) {
				continue
			}
			if fieldStates == nil {
				fieldStates = make(map[string]regionRefState)
				unionStates = make([]regionRefState, 0, len(fields))
			}
			fieldStates[field.Name] = fieldState
			unionStates = append(unionStates, fieldState)
		}
		if len(unionStates) == 0 {
			return regionRefState{}, false
		}
		return mergeRegionRefStatesWithExplicitFields(unionStates, fieldStates)
	case *ast.ListComprehensionExpr:
		// The result owns its buffer, but its elements can still borrow
		// storage. Read the facts recorded with the loop binders in scope.
		state, known := a.comprehensionElementStates[n]
		if !known || !hasRegionProvenance(state) {
			return regionRefState{}, false
		}
		merged := cloneRegionRefState(state)
		merged.Fields = map[string]regionRefState{regionAnyIndexFieldKey(): state}
		merged.PackedStoreSummaryKnown = false
		return withPackedStoreProvenanceSummary(merged), true
	case *ast.ListLitExpr:
		var elemStates []regionRefState
		var fieldStates map[string]regionRefState
		for i, elem := range n.Elems {
			if state, ok := a.regionRefStateForExpr(elem); ok && hasRegionProvenance(state) {
				if fieldStates == nil {
					fieldStates = make(map[string]regionRefState)
				}
				if elemStates == nil {
					elemStates = make([]regionRefState, 0, len(n.Elems))
				}
				elemStates = append(elemStates, state)
				fieldStates[regionIndexFieldKey(int64(i))] = state
			}
		}
		// Dict-literal keys (`{k: v}`) can carry region provenance too; they are not
		// positionally index-addressable, so fold them into the union (and thus the
		// wildcard element bucket) rather than a numbered slot (deep audit #16).
		for _, keyExpr := range n.Keys {
			if state, ok := a.regionRefStateForExpr(keyExpr); ok && hasRegionProvenance(state) {
				if elemStates == nil {
					elemStates = make([]regionRefState, 0, len(n.Keys))
				}
				elemStates = append(elemStates, state)
			}
		}
		merged, ok := mergeRegionRefStates(elemStates...)
		if !ok {
			return regionRefState{}, false
		}
		if len(fieldStates) != 0 {
			fieldStates[regionAnyIndexFieldKey()] = cloneRegionRefState(merged)
			merged.Fields = fieldStates
			merged.PackedStoreSummaryKnown = false
		}
		return withPackedStoreProvenanceSummary(merged), true
	case *ast.FieldExpr:
		// A value in a tied field lives in its holder's region: it is valid while the holder is.
		if state, ok := a.tiedPlaceProvenance(n); ok {
			return state, true
		}
		if enumType, variant, ok := a.enumConstructorInfoFromFieldExpr(n); ok && enumType != nil && variant != nil && enumType.Packed && len(variant.Payload) == 0 {
			if state, ok := a.activePackedStoreRegionState(enumType); ok {
				return state, true
			}
			return regionRefState{}, false
		}
		// docs/128: a field whose declared type reaches only program-lived bytes depends on no
		// local region, whatever region holds the struct itself.
		if len(a.programRegions) != 0 && a.provenanceAddrOfDepth == 0 {
			if fieldType := a.exprType(n); fieldType != nil && a.typeCanContainRegionRefs(fieldType, map[string]bool{}) && a.typeIsProgramLivedCached(fieldType) {
				return regionRefState{}, true
			}
		}
		if n.Field == "tags" {
			if storeType, ok := a.exprType(n.Object).(*PackedEnumStoreType); ok && IsFrozenPackedEnumStoreType(storeType) {
				return a.regionRefStateForExpr(n.Object)
			}
		}
		state, ok := a.regionRefStateForExpr(n.Object)
		if !ok {
			return regionRefState{}, false
		}
		if projected, ok := projectRegionFieldState(state, n.Field); ok {
			return projected, true
		}
		// A value whose provenance does not tell its parts apart (a call's tuple result, the raw
		// buffer pointer of a builtin view or container) may hold any of its storage in each
		// part that can hold some.
		if len(state.Fields) == 0 && hasRegionProvenance(state) {
			if fieldType := a.exprType(n); fieldType != nil && a.typeCanContainRegionRefs(fieldType, map[string]bool{}) {
				return cloneRegionRefState(state), true
			}
		}
		return regionRefState{}, false
	case *ast.IndexExpr:
		if n.Fallback != nil {
			return a.regionRefStateForRecoveredExpr(&ast.IndexExpr{Position: n.Position, Object: n.Object, Index: n.Index}, n.Fallback)
		}
		if viewType, ok := a.exprType(n.Object).(*ViewType); ok && viewType.SurfaceName == "packedtags" {
			return a.regionRefStateForExpr(n.Object)
		}
		resultType := a.exprType(n)
		if resultType == nil || !a.typeCanContainRegionRefs(resultType, map[string]bool{}) {
			return regionRefState{}, false
		}
		// docs/128: an element whose declared type reaches only program-lived bytes depends on
		// no local region, whatever region holds the container (the FieldExpr rule above).
		if len(a.programRegions) != 0 && a.provenanceAddrOfDepth == 0 && a.typeIsProgramLivedCached(resultType) {
			return regionRefState{}, true
		}
		state, ok := a.regionRefStateForIndexElement(n)
		// An element that owns arena storage (`xs[0]` of a `darray[darray[u8]]`) copies only a
		// header; its backing may live anywhere that outlives the container — including the
		// container's own region, where nothing else records it. Bound it by the container's
		// region unless the container's element tracker already names every element's storage
		// (elementStorageState), which is exact and does not over-approximate.
		_, tracked := a.localContainerElementState(n)
		if !tracked && a.typeMayOwnArenaStorage(resultType, map[string]bool{}) {
			if owner, ownerOK := a.containerRegionDependency(a.exprType(n.Object)); ownerOK {
				if !ok {
					return owner, true
				}
				if merged, mergedOK := mergeRegionRefStates(state, owner); mergedOK {
					return merged, true
				}
			}
		}
		return state, ok
	case *ast.SliceExpr:
		if viewType, ok := a.exprType(n.Object).(*ViewType); ok && viewType.SurfaceName == "packedtags" {
			return a.regionRefStateForExpr(n.Object)
		}
		resultType := a.exprType(n)
		if resultType == nil || !a.typeCanContainRegionRefs(resultType, map[string]bool{}) {
			return regionRefState{}, false
		}
		state, ok := a.regionRefStateForExpr(n.Object)
		if !ok || !hasRegionProvenance(state) {
			return regionRefState{}, false
		}
		return summarizeRegionIndexStates(state)
	case *ast.BinaryExpr:
		// Pointer arithmetic (`p + n`, `n + p`, `p - n`) stays inside the pointee's buffer.
		if binaryExprRequiresUnsafePointerArithmetic(n.Op, a.exprType(n.Left), a.exprType(n.Right)) {
			if _, ok := a.exprType(n.Left).(*RefType); ok {
				return a.regionRefStateForExpr(n.Left)
			}
			return a.regionRefStateForExpr(n.Right)
		}
		return regionRefState{}, false
	case *ast.TryExpr:
		return a.regionRefStateForRecoveredExpr(n.Value, n.Fallback)
	case *ast.CatchExpr:
		return a.yieldedRegionStateOfArms(a.valueTails(n))
	case *ast.UnwrapElseExpr:
		return a.regionRefStateForRecoveredExpr(n.Value, n.Fallback)
	case *ast.GetExpr:
		return a.regionRefStateForRecoveredExpr(n.Value, n.Fallback)
	case *ast.MatchExpr:
		return a.regionRefStateForMatchArms(n)
	case *ast.ExprBlock:
		// A value block yields its tail value (a `match` written as a binding's value is one).
		// A block with statements of its own yields what its tail held in the block's scope.
		if len(n.Stmts) != 0 {
			if _, recorded := a.lookupYieldedFacts(n.Value); !recorded {
				return regionRefState{}, false
			}
		}
		return a.yieldedRegionState(n.Value)
	case *ast.TernaryExpr:
		left, leftOK := a.yieldedRegionState(n.Value)
		right, rightOK := a.yieldedRegionState(n.Alt)
		if !leftOK && !rightOK {
			return regionRefState{}, false
		}
		if leftOK && rightOK {
			return mergeRegionRefStates(left, right)
		}
		if leftOK {
			return cloneRegionRefState(left), true
		}
		return cloneRegionRefState(right), true
	case *ast.CallExpr:
		return a.regionRefStateForCall(n)
	default:
		return regionRefState{}, false
	}
}
