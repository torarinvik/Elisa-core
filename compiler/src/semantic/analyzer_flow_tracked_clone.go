package semantic

import (
	"elisacore/src/ast"
	"maps"
)

func (a *Analyzer) cloneBorrowedOwnerRefBindings() map[*Symbol]borrowedOwnerRefState {
	if a.currentBorrowedOwnerRefs == nil {
		return nil
	}
	cloned := make(map[*Symbol]borrowedOwnerRefState, len(a.currentBorrowedOwnerRefs))
	for sym, state := range a.currentBorrowedOwnerRefs {
		cloned[sym] = cloneBorrowedOwnerRefState(state)
	}
	return cloned
}

func (a *Analyzer) cloneFunctionValueType(fn *FuncType) *FuncType {
	if fn == nil {
		return nil
	}
	cloned, _ := a.substituteType(fn, nil, nil, nil, nil).(*FuncType)
	return cloned
}

func (a *Analyzer) cloneFunctionValueBindings() map[*Symbol]*FuncType {
	if a.currentFunctionValues == nil {
		return nil
	}
	cloned := make(map[*Symbol]*FuncType, len(a.currentFunctionValues))
	for sym, fn := range a.currentFunctionValues {
		cloned[sym] = a.cloneFunctionValueType(fn)
	}
	return cloned
}

func (a *Analyzer) cloneTrackedValueType(t Type) Type {
	if t == nil {
		return nil
	}
	switch t.(type) {
	case *BuiltinType, *TypeParamType, *NeverType, *NullType, *InvalidType, *ErrorSetType, *EnumType, *OpaqueType:
		return t
	}
	var memo trackedCloneMemo
	memo.sharePointerFree = true
	return a.cloneTrackedValueTypeWithMemoDepth(t, &memo, 0)
}

func (a *Analyzer) cloneTrackedValueTypeWithSeen(t Type, seen map[Type]Type) Type {
	return a.cloneTrackedValueTypeWithSeenDepth(t, seen, 0)
}

func (a *Analyzer) cloneTrackedValueTypeWithSeenDepth(t Type, seen map[Type]Type, depth int) Type {
	memo := trackedCloneMemo{large: seen}
	return a.cloneTrackedValueTypeWithMemoDepth(t, &memo, depth)
}

func (a *Analyzer) cloneTrackedValueTypeWithMemoDepth(t Type, memo *trackedCloneMemo, depth int) Type {
	if t == nil {
		return nil
	}
	if depth > semanticCloneDepthLimit {
		a.reportSemanticDepthLimit("tracked-type clone", semanticCloneDepthLimit)
		return invalidType
	}
	// Implicit memos never record immutable leaves. Explicit memos must still
	// consult their caller-provided replacements before returning a leaf.
	if memo.sharePointerFree {
		switch t.(type) {
		case *BuiltinType, *TypeParamType, *NeverType, *NullType, *InvalidType, *ErrorSetType, *EnumType, *OpaqueType:
			return t
		}
	}
	if cloned, ok := memo.get(t); ok {
		return cloned
	}
	// Preserve the traversal depth when sharing a pointer-free subtree: resetting
	// it here could return an over-deep graph just before the clone limit.
	if memo.sharePointerFree && a != nil && a.returnTypeHasNoReferences(t, depth) {
		return t
	}
	switch tt := t.(type) {
	case *StructType:
		cloned := *tt
		cloned.Fields = make(map[string]Field, len(tt.Fields))
		clonedPtr := &cloned
		memo.setNew(t, clonedPtr)
		for name, field := range tt.Fields {
			field.Type = a.cloneTrackedValueTypeWithMemoDepth(field.Type, memo, depth+1)
			if IsInvalidType(field.Type) {
				memo.set(t, invalidType)
				return invalidType
			}
			cloned.Fields[name] = field
		}
		return clonedPtr
	case *GenericInstanceType:
		cloned := *tt
		cloned.Args = make([]Type, len(tt.Args))
		memo.setNew(t, &cloned)
		for i, arg := range tt.Args {
			cloned.Args[i] = a.cloneTrackedValueTypeWithMemoDepth(arg, memo, depth+1)
			if IsInvalidType(cloned.Args[i]) {
				memo.set(t, invalidType)
				return invalidType
			}
		}
		cloned.Base = a.cloneTrackedValueTypeWithMemoDepth(tt.Base, memo, depth+1)
		if IsInvalidType(cloned.Base) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *RefType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Elem = a.cloneTrackedValueTypeWithMemoDepth(tt.Elem, memo, depth+1)
		if IsInvalidType(cloned.Elem) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *ArrayType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Elem = a.cloneTrackedValueTypeWithMemoDepth(tt.Elem, memo, depth+1)
		if IsInvalidType(cloned.Elem) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *DArrayType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Elem = a.cloneTrackedValueTypeWithMemoDepth(tt.Elem, memo, depth+1)
		if IsInvalidType(cloned.Elem) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *OptionalType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Value = a.cloneTrackedValueTypeWithMemoDepth(tt.Value, memo, depth+1)
		if IsInvalidType(cloned.Value) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *ViewType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Elem = a.cloneTrackedValueTypeWithMemoDepth(tt.Elem, memo, depth+1)
		if IsInvalidType(cloned.Elem) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *DictType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Key = a.cloneTrackedValueTypeWithMemoDepth(tt.Key, memo, depth+1)
		if IsInvalidType(cloned.Key) {
			memo.set(t, invalidType)
			return invalidType
		}
		cloned.Value = a.cloneTrackedValueTypeWithMemoDepth(tt.Value, memo, depth+1)
		if IsInvalidType(cloned.Value) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *FuncType:
		cloned, _ := a.substituteType(tt, nil, nil, nil, nil).(*FuncType)
		if cloned == nil {
			return nil
		}
		memo.setNew(t, cloned)
		return cloned
	case *ErrorUnionType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.Value = a.cloneTrackedValueTypeWithMemoDepth(tt.Value, memo, depth+1)
		if IsInvalidType(cloned.Value) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *PackedEnumStoreType:
		cloned := *tt
		memo.setNew(t, &cloned)
		cloned.State = a.cloneTrackedValueTypeWithMemoDepth(tt.State, memo, depth+1)
		if IsInvalidType(cloned.State) {
			memo.set(t, invalidType)
			return invalidType
		}
		return &cloned
	case *CStrType:
		cloned := *tt
		memo.setNew(t, &cloned)
		return &cloned
	case *SViewType:
		cloned := *tt
		memo.setNew(t, &cloned)
		return &cloned
	case *BuiltinType, *TypeParamType, *NeverType, *NullType, *InvalidType, *ErrorSetType, *EnumType, *OpaqueType:
		// These leaves retain identity and cannot recurse. Recording them in the
		// cycle map adds work without providing a clone or closing a cycle.
		return t
	default:
		cloned := a.substituteType(t, nil, nil, nil, nil)
		if IsInvalidType(cloned) {
			memo.set(t, invalidType)
			return invalidType
		}
		memo.setNew(t, cloned)
		return cloned
	}
}

func (a *Analyzer) cloneTrackedTypesByRoot(src map[*Symbol]Type) map[*Symbol]Type {
	if len(src) == 0 {
		return nil
	}
	cloned := make(map[*Symbol]Type, len(src))
	for sym, tracked := range src {
		cloned[sym] = a.cloneTrackedValueType(tracked)
	}
	return cloned
}

func trackedNamedStateStructBase(t Type) (*StructType, bool) {
	switch tt := t.(type) {
	case *AggregateStateType:
		return trackedNamedStateStructBase(tt.Base)
	default:
		return namedStateStructBase(t)
	}
}

func trackedNamedStateCurrentArg(t Type) (Type, bool) {
	switch tt := t.(type) {
	case *AggregateStateType:
		return trackedNamedStateCurrentArg(tt.Base)
	default:
		return namedStateCurrentArg(t)
	}
}

func replaceTrackedNamedStateArg(template Type, state Type) Type {
	switch tt := template.(type) {
	case *AggregateStateType:
		inner := replaceTrackedNamedStateArg(tt.Base, state)
		if inner == nil {
			return nil
		}
		return cloneAggregateStateWithBase(inner, aggregateStateStates(tt))
	default:
		base, ok := namedStateStructBase(template)
		if !ok || base == nil {
			return nil
		}
		return instantiateNamedStateStructLiteralType(base, template, state)
	}
}

func applyNamedStateFromActualType(template Type, actual Type) (Type, bool) {
	templateBase, ok := trackedNamedStateStructBase(template)
	if !ok || templateBase == nil {
		return nil, false
	}
	actualBase, ok := trackedNamedStateStructBase(actual)
	if !ok || actualBase == nil || actualBase.Name != templateBase.Name {
		return nil, false
	}
	state, ok := trackedNamedStateCurrentArg(actual)
	if !ok || state == nil {
		return nil, false
	}
	replaced := replaceTrackedNamedStateArg(template, state)
	if replaced == nil {
		return nil, false
	}
	return replaced, true
}

func (a *Analyzer) mergeTrackedNamedStateValueTypes(dst Type, src Type) (Type, bool) {
	if dst == nil || src == nil {
		return nil, false
	}
	switch dt := dst.(type) {
	case *RefType:
		// A borrowed typestate subject joins through its reference: the
		// referent's states are merged and the reference itself must agree.
		st, ok := src.(*RefType)
		if !ok || dt == nil || st == nil {
			return nil, false
		}
		sameShape := *st
		sameShape.Elem = dt.Elem
		if !SameType(dt, &sameShape) {
			return nil, false
		}
		mergedElem, ok := a.mergeTrackedNamedStateValueTypes(dt.Elem, st.Elem)
		if !ok {
			return nil, false
		}
		merged := *dt
		merged.Elem = mergedElem
		return &merged, true
	case *AggregateStateType:
		st, ok := src.(*AggregateStateType)
		if !ok || !sameAggregateStateLists(aggregateStateStates(dt), aggregateStateStates(st)) {
			return nil, false
		}
		mergedBase, ok := a.mergeTrackedNamedStateValueTypes(dt.Base, st.Base)
		if !ok {
			mergedBase, ok = a.mergeSpecializedValueTypes(dt.Base, st.Base)
			if !ok {
				return nil, false
			}
		}
		return cloneAggregateStateWithBase(mergedBase, aggregateStateStates(dt)), true
	case *StructStateCaseType, *StructStateSetType:
		merged := mergeNamedStateTypes(dst, src, nil)
		if IsInvalidType(merged) {
			return nil, false
		}
		return merged, true
	case *GenericInstanceType:
		st, ok := src.(*GenericInstanceType)
		if !ok || dt.Name != st.Name || len(dt.Args) != len(st.Args) {
			return nil, false
		}
		base, ok := dt.Base.(*StructType)
		if !ok || base == nil {
			return nil, false
		}
		stateIndex := namedStateArgIndex(base)
		if stateIndex < 0 {
			return nil, false
		}
		mergedBase, ok := a.mergeSpecializedValueTypes(dt.Base, st.Base)
		if !ok {
			return nil, false
		}
		args := make([]Type, len(dt.Args))
		for i := range dt.Args {
			if i == stateIndex {
				mergedArg := mergeNamedStateTypes(dt.Args[i], st.Args[i], base.NamedStateCases)
				if IsInvalidType(mergedArg) {
					return nil, false
				}
				args[i] = mergedArg
				continue
			}
			if !SameType(dt.Args[i], st.Args[i]) {
				return nil, false
			}
			args[i] = a.cloneTrackedValueType(dt.Args[i])
		}
		cloned := *dt
		cloned.Base = mergedBase
		cloned.Args = args
		return &cloned, true
	default:
		return nil, false
	}
}

// Stored tracked value types are never edited in place (see shareTrackedValueType),
// so a snapshot of the bindings can share them; deep-copying here was ~1 GB per seed.
func (a *Analyzer) cloneSpecializedValueTypeBindings() map[*Symbol]Type {
	return a.snapshotSpecializedValueTypes(a.currentSpecializedValueTypes)
}

// Entry clones belong to one analysis path. Its result may take that binding
// map before the parent is restored; stored type values remain immutable. Keep
// the same debug sharing records as a copied snapshot without another map copy.
func (a *Analyzer) snapshotPrivateSpecializedValueTypes() map[*Symbol]Type {
	if trackedShareCheck {
		for _, typ := range a.currentSpecializedValueTypes {
			a.shareTrackedValueType(typ)
		}
	}
	return a.currentSpecializedValueTypes
}

func (a *Analyzer) snapshotSpecializedValueTypes(src map[*Symbol]Type) map[*Symbol]Type {
	if src == nil {
		return nil
	}
	if !trackedShareCheck {
		return maps.Clone(src)
	}
	cloned := make(map[*Symbol]Type, len(src))
	for sym, typ := range src {
		cloned[sym] = a.shareTrackedValueType(typ)
	}
	return cloned
}

func (a *Analyzer) cloneTrackedValueTypeMapWithSeen(src map[*Symbol]Type, seen map[Type]Type) map[*Symbol]Type {
	if src == nil {
		return nil
	}
	memo := trackedCloneMemo{large: seen, spillHint: 4 * len(src), sharePointerFree: seen == nil}
	cloned := make(map[*Symbol]Type, len(src))
	for sym, typ := range src {
		cloned[sym] = a.cloneTrackedValueTypeWithMemoDepth(typ, &memo, 0)
	}
	return cloned
}

func (a *Analyzer) cloneValueBindings() map[*Symbol]ast.Expr {
	return maps.Clone(a.currentValueBindings)
}
