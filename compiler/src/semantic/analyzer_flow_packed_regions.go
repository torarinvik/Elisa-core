package semantic

import (
	"elisacore/src/ast"
	"maps"
)

func (a *Analyzer) clonePackedStores() map[string]*PackedEnumStoreType {
	return maps.Clone(a.currentPackedStores)
}

func (a *Analyzer) clonePackedStoreResolutions() map[*Symbol]packedStoreResolution {
	return maps.Clone(a.currentPackedStoreResolutions)
}

func (a *Analyzer) bindActivePackedStoreType(t Type) {
	storeType, ok := t.(*PackedEnumStoreType)
	if !ok || storeType == nil || storeType.Enum == nil {
		return
	}
	if a.currentPackedStores == nil {
		a.currentPackedStores = map[string]*PackedEnumStoreType{}
	}
	a.currentPackedStores[storeType.Enum.Root().Name] = storeType // docs/77: one store per hierarchy root
}

func (a *Analyzer) lookupPackedStore(enumType *EnumType) (*PackedEnumStoreType, bool) {
	if a.currentPackedStores == nil || enumType == nil {
		return nil, false
	}
	store, ok := a.currentPackedStores[enumType.Root().Name]
	if !ok || store == nil {
		return nil, false
	}
	return store, true
}

func (a *Analyzer) lookupRegionMark(name string) (*Symbol, regionMarkState) {
	if a.currentScope == nil {
		return nil, regionMarkState{}
	}
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym.Kind != SymbolRegionMark {
		return nil, regionMarkState{}
	}
	state, ok := a.currentRegionMarks[sym]
	if !ok {
		return nil, regionMarkState{}
	}
	return sym, state
}

func (a *Analyzer) lookupCheckpoint(name string) (*Symbol, checkpointState) {
	if a.currentScope == nil {
		return nil, checkpointState{}
	}
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym.Kind != SymbolCheckpoint {
		return nil, checkpointState{}
	}
	state, ok := a.currentCheckpoints[sym]
	if !ok {
		return nil, checkpointState{}
	}
	return sym, state
}

func (a *Analyzer) lookupRegionState(name string) (*Symbol, regionState) {
	if a.currentScope == nil {
		return nil, regionState{}
	}
	sym, ok := a.currentScope.Lookup(name)
	if !ok {
		return nil, regionState{}
	}
	// A region owner is anything registered in currentRegions: a `region` decl
	// (SymbolRegion) OR a local that received an owned region from a
	// `return move <region>` call (SymbolLocal — see markReceivedOwnedRegion).
	state, ok := a.currentRegions[sym]
	if !ok {
		return nil, regionState{}
	}
	return sym, state
}

func (a *Analyzer) recordRegionRefBinding(sym *Symbol, value ast.Expr) {
	if a.currentRegionRefs == nil || sym == nil {
		return
	}
	if storeType, ok := sym.Type.(*PackedEnumStoreType); ok {
		if state, ok := a.regionRefStateForExpr(value); ok && hasPackedStoreDependencies(state) {
			a.recordResolvedRegionRefBinding(sym, state)
			return
		}
		a.recordResolvedRegionRefBinding(sym, regionRefStateFromPackedStoreDependency(sym, storeType))
		return
	}
	if isScalarValueType(sym.Type) {
		// A scalar copy holds no address, so freeing the source's region cannot invalidate it.
		a.deleteCurrentRegionRefState(sym)
		return
	}
	state, ok := a.regionRefStateForExpr(value)
	if ok && hasRegionProvenance(state) {
		a.recordResolvedRegionRefBinding(sym, state)
		return
	}
	// Container `@r` provenance lives in the declared TYPE (DArrayType.Region etc.),
	// not the initializer expression (`= []` carries none). Derive the region
	// dependency from the type so a `darray[T] @r` binding is tracked exactly like a
	// `new[r]` borrow: invalidated when r is destroyed/reset, and recognized as
	// region-backed by promote.
	if cstate, cok := a.containerRegionDependency(sym.Type); cok {
		a.recordResolvedRegionRefBinding(sym, cstate)
		return
	}
	if ok {
		a.recordResolvedRegionRefBinding(sym, state)
		return
	}
	a.deleteCurrentRegionRefState(sym)
}

// isScalarValueType reports a builtin scalar (integer, float, bool or char) value type.
func isScalarValueType(typ Type) bool {
	switch scalar := typ.(type) {
	case *BuiltinType:
		return scalar != nil && isScalarBuiltinName(scalar.Name)
	case *BitIntType:
		return scalar != nil
	}
	return false
}

// containerRegionDependency derives a region dependency from a binding's declared
// container type (DArrayType/DictType/CStrType/SViewType all carry a `.Region`).
// Returns false for non-container types, region params not resolvable to a concrete
// live region, or an already-destroyed region.
func (a *Analyzer) containerRegionDependency(typ Type) (regionRefState, bool) {
	region := containerTypeRegion(typ)
	if region == "" {
		return regionRefState{}, false
	}
	sym, state := a.lookupRegionState(region)
	if sym == nil {
		return a.arenaReferenceRegionDependency(region)
	}
	if state.Destroyed {
		return regionRefState{}, false
	}
	return regionRefStateFromDependency(sym, state.Generation), true
}

func containerTypeRegion(typ Type) string {
	switch t := StripAggregateStateType(stripRefForBounds(typ)).(type) {
	case *DArrayType:
		return t.Region
	case *DictType:
		return t.Region
	case *SetType:
		return t.Region
	case *CStrType:
		return t.Region
	case *SViewType:
		return t.Region
	case *ViewType:
		return t.Region
	case *GenericInstanceType:
		return t.Region
	case *TupleType, *OptionalType, *ErrorUnionType, *ArrayType, *AggregateStateType, *StructType:
		return commonExplicitTypeRegion(t)
	}
	return ""
}

// typeCanCarryRegion reports whether a type has a region field at all — i.e. whether
// a `@r` annotation on it is meaningful. References carry a region too, but they are
// resolved on a separate path; this gates the builtin/scalar case (`i32 @r` is rejected).
func typeCanCarryRegion(typ Type) bool {
	switch StripAggregateStateType(typ).(type) {
	case *DArrayType, *DictType, *SetType, *CStrType, *SViewType, *ViewType, *GenericInstanceType, *RefType:
		return true
	}
	return false
}

// stampAggregateRegion ties every borrowed/region-owned leaf in an aggregate to
// one lifetime. A region on a tuple is not merely metadata on the tuple shell:
// projections must retain the same lifetime or a returned field could outlive
// the aggregate's backing storage.
func stampAggregateRegion(typ Type, region string) (Type, bool, bool) {
	if typ == nil || region == "" {
		return typ, false, false
	}
	switch value := typ.(type) {
	case *DArrayType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *DictType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *SetType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *CStrType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *SViewType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *ViewType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *GenericInstanceType:
		clone := *value
		found, conflict := stampRegionField(&clone.Region, region)
		return &clone, found, conflict
	case *RefType:
		clone := *value
		if clone.Region != "" && clone.Region != region {
			return typ, false, true
		}
		stampedElem, elemCarriesRegion, elemConflicts := stampAggregateRegion(clone.Elem, region)
		if elemConflicts {
			return typ, false, true
		}
		if elemCarriesRegion {
			clone.Elem = stampedElem
			return &clone, true, false
		}
		clone.Region = region
		return &clone, true, false
	case *TupleType:
		clone := &TupleType{Fields: append([]TupleField(nil), value.Fields...)}
		found := false
		for index := range clone.Fields {
			stampedField, fieldCarriesRegion, conflicts := stampAggregateRegion(clone.Fields[index].Type, region)
			if conflicts {
				return typ, false, true
			}
			if fieldCarriesRegion {
				clone.Fields[index].Type = stampedField
				found = true
			}
		}
		return clone, found, false
	case *OptionalType:
		stampedValue, found, conflicts := stampAggregateRegion(value.Value, region)
		if !found || conflicts {
			return typ, found, conflicts
		}
		return &OptionalType{Value: stampedValue}, true, false
	case *ErrorUnionType:
		stampedValue, found, conflicts := stampAggregateRegion(value.Value, region)
		if !found || conflicts {
			return typ, found, conflicts
		}
		return &ErrorUnionType{Value: stampedValue, Errors: value.Errors}, true, false
	case *ArrayType:
		stampedElem, found, conflicts := stampAggregateRegion(value.Elem, region)
		if !found || conflicts {
			return typ, found, conflicts
		}
		clone := *value
		clone.Elem = stampedElem
		return &clone, true, false
	case *AggregateStateType:
		stampedBase, found, conflicts := stampAggregateRegion(value.Base, region)
		if !found || conflicts {
			return typ, found, conflicts
		}
		clone := *value
		clone.Base = stampedBase
		return &clone, true, false
	default:
		return typ, false, false
	}
}

func stampRegionField(current *string, region string) (bool, bool) {
	if *current != "" && *current != region {
		return false, true
	}
	*current = region
	return true, false
}

// stampContainerRegion returns a shallow clone of a region-carrying container
// type with its Region set to `region`, but ONLY when the container currently
// has no region of its own. It reports whether a stamp was applied. This is the
// "region belongs to the container, not the reference" normalization: a `@r`
// written on a reference-to-container param (`darray[T]& @r`) is pushed down
// onto the container Elem so it lands in the same place the argument side already
// puts it (`&v` over `v: darray[T] @a` carries the region on the inner darray).
// Without this the two regions sit on different type levels and the region
// parameter never unifies (see darrayGrowthOwner / collectRegionBinding).
func stampContainerRegion(t Type, region string) (Type, bool) {
	if region == "" {
		return t, false
	}
	switch c := t.(type) {
	case *DArrayType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	case *DictType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	case *SetType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	case *CStrType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	case *ViewType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	case *SViewType:
		if c.Region != "" {
			return t, false
		}
		clone := *c
		clone.Region = region
		return &clone, true
	}
	return t, false
}

func (a *Analyzer) freezeMovedPackedStoreSource(expr ast.Expr) (*Symbol, *PackedEnumStoreType, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return nil, nil, false
	}
	arg, ok := a.freezeStoreArg(call)
	if !ok {
		return nil, nil, false
	}
	moved, ok := explicitMoveOperand(arg)
	if !ok {
		return nil, nil, false
	}
	ident, ok := moved.(*ast.Ident)
	if !ok || a.currentScope == nil {
		return nil, nil, false
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok {
		return nil, nil, false
	}
	storeType, ok := sym.Type.(*PackedEnumStoreType)
	if !ok {
		return nil, nil, false
	}
	return sym, storeType, true
}

func (a *Analyzer) resolvePackedStoreDependency(store *Symbol, dep packedStoreDependencyState) (*Symbol, packedStoreDependencyState, bool) {
	if store == nil || len(a.currentPackedStoreResolutions) == 0 {
		return store, dep, false
	}
	resolvedStore := store
	resolvedDep := dep
	changed := false
	seen := map[*Symbol]bool{}
	for resolvedStore != nil {
		if seen[resolvedStore] {
			break
		}
		seen[resolvedStore] = true
		resolution, ok := a.currentPackedStoreResolutions[resolvedStore]
		if !ok {
			break
		}
		if resolution.Type != nil && resolution.Type != resolvedDep.Type {
			resolvedDep.Type = resolution.Type
			changed = true
		}
		if resolution.Symbol == nil || resolution.Symbol == resolvedStore {
			break
		}
		resolvedStore = resolution.Symbol
		changed = true
	}
	if changed && a.currentPackedStoreResolutions != nil {
		a.currentPackedStoreResolutions[store] = packedStoreResolution{Symbol: resolvedStore, Type: resolvedDep.Type}
	}
	return resolvedStore, resolvedDep, changed
}

func (a *Analyzer) resolvePackedStoreDependenciesInState(state regionRefState) (regionRefState, bool) {
	if len(a.currentPackedStoreResolutions) == 0 || !hasPackedStoreDependencies(state) {
		return state, false
	}
	changed := false
	storeDepsCloned := false
	fieldsCloned := false
	for _, store := range sortedSymbolKeys(state.StoreDeps) { // map: snapshot + sort — the loop rewrites keys, and colliding targets must resolve the same way every run
		dep, present := state.StoreDeps[store]
		if !present {
			continue
		}
		nextStore, nextDep, depChanged := a.resolvePackedStoreDependency(store, dep)
		if !depChanged {
			continue
		}
		if !storeDepsCloned {
			state.StoreDeps = clonePackedStoreDependencyStates(state.StoreDeps)
			storeDepsCloned = true
		}
		delete(state.StoreDeps, store)
		state.StoreDeps[nextStore] = nextDep
		changed = true
	}
	for name, fieldState := range state.Fields {
		if !hasPackedStoreDependencies(fieldState) {
			continue
		}
		nextField, fieldChanged := a.resolvePackedStoreDependenciesInState(fieldState)
		if !fieldChanged {
			continue
		}
		if !fieldsCloned {
			state.Fields = cloneRegionRefFields(state.Fields)
			fieldsCloned = true
		}
		state.Fields[name] = nextField
		changed = true
	}
	if changed {
		state.PackedStoreSummaryKnown = false
		state = withPackedStoreProvenanceSummary(state)
	}
	return state, changed
}

func (a *Analyzer) canonicalizeStoredRegionRefBinding(sym *Symbol, state regionRefState) regionRefState {
	nextState, changed := a.resolvePackedStoreDependenciesInState(state)
	if changed && a.currentRegionRefs != nil && sym != nil {
		a.setCurrentRegionRefState(sym, nextState)
	}
	return nextState
}

func (a *Analyzer) recordResolvedRegionRefBinding(sym *Symbol, state regionRefState) {
	if a.currentRegionRefs == nil || sym == nil {
		return
	}
	if !hasRegionProvenance(state) {
		a.deleteCurrentRegionRefState(sym)
		return
	}
	state, _ = a.resolvePackedStoreDependenciesInState(state)
	state = withPackedStoreProvenanceSummary(state)
	a.setCurrentRegionRefState(sym, cloneRegionRefStateSharedFields(state))
}

func (a *Analyzer) recordRegionRefAssignment(target ast.Expr, value ast.Expr) {
	ident, ok := target.(*ast.Ident)
	if !ok || a.currentScope == nil {
		return
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok {
		return
	}
	a.recordRegionRefBinding(sym, value)
}

func (a *Analyzer) remapPackedStoreDependencies(from *Symbol, to *Symbol, nextType *PackedEnumStoreType) {
	if from == nil || to == nil || nextType == nil {
		return
	}
	resolvedTo, resolvedDep, _ := a.resolvePackedStoreDependency(to, packedStoreDependencyState{Type: nextType})
	if a.currentPackedStoreResolutions == nil {
		a.currentPackedStoreResolutions = map[*Symbol]packedStoreResolution{}
	}
	a.currentPackedStoreResolutions[from] = packedStoreResolution{Symbol: resolvedTo, Type: resolvedDep.Type}
}

func remapPackedStoreDependencyInState(state regionRefState, from *Symbol, to *Symbol, nextType *PackedEnumStoreType) (regionRefState, bool) {
	changed := false
	storeDepsCloned := false
	fieldsCloned := false
	if dep, ok := state.StoreDeps[from]; ok {
		if !storeDepsCloned {
			state.StoreDeps = clonePackedStoreDependencyStates(state.StoreDeps)
			storeDepsCloned = true
		}
		delete(state.StoreDeps, from)
		dep.Type = nextType
		state.StoreDeps[to] = dep
		changed = true
	}
	for name, fieldState := range state.Fields {
		nextField, fieldChanged := remapPackedStoreDependencyInState(fieldState, from, to, nextType)
		if !fieldChanged {
			continue
		}
		if !fieldsCloned {
			state.Fields = cloneRegionRefFields(state.Fields)
			fieldsCloned = true
		}
		state.Fields[name] = nextField
		changed = true
	}
	if changed {
		state.PackedStoreSummaryKnown = false
		state = withPackedStoreProvenanceSummary(state)
	}
	return state, changed
}

func (a *Analyzer) invalidateRegionRefs(region *Symbol, predicate func(regionDependencyState) bool, reason string) {
	if a.currentRegionRefs == nil || region == nil {
		return
	}
	for sym, state := range a.currentRegionRefs {
		nextState, changed := invalidateRegionDependencyInState(state, region, predicate, reason)
		if changed {
			a.setCurrentRegionRefState(sym, nextState)
		}
	}
}

func (a *Analyzer) invalidateRegionMarks(region *Symbol, predicate func(regionMarkState) bool, reason string) {
	if a.currentRegionMarks == nil || region == nil {
		return
	}
	for sym, state := range a.currentRegionMarks {
		if state.Region != region || !state.Valid {
			continue
		}
		if predicate != nil && !predicate(state) {
			continue
		}
		state.Valid = false
		state.InvalidatedBy = reason
		a.currentRegionMarks[sym] = state
	}
}
