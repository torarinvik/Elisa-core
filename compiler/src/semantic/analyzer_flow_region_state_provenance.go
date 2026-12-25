package semantic

import (
	"maps"
	"reflect"
	"slices"

	"elisacore/src/ast"
)

func firstInvalidRegionDependency(state regionRefState) (*Symbol, regionDependencyState, bool) {
	for _, region := range sortedSymbolKeys(state.Deps) { // map: sort so the reported dependency is stable
		dep := state.Deps[region]
		if !dep.Valid {
			return region, dep, true
		}
	}
	return nil, regionDependencyState{}, false
}

func regionRefFieldsIdentity(fields map[string]regionRefState) uintptr {
	if len(fields) == 0 {
		return 0
	}
	return reflect.ValueOf(fields).Pointer()
}

func abstractParamOnlyRegionRefState(state regionRefState) (regionRefState, bool) {
	if state.ParamOnlySummary {
		return cloneRegionRefState(state), true
	}
	filtered, ok, _ := abstractParamOnlyRegionRefStateWithSeen(state, map[uintptr]struct{}{})
	if !ok {
		return regionRefState{}, false
	}
	return filtered, true
}

func abstractParamOnlyRegionRefStateWithSeen(state regionRefState, seen map[uintptr]struct{}) (regionRefState, bool, bool) {
	if !hasRegionProvenance(state) {
		return regionRefState{}, false, false
	}
	out := state
	changed := len(state.Deps) != 0 || len(state.StoreDeps) != 0 || !state.PackedStoreSummaryKnown || !state.ParamOnlySummary
	if len(state.Deps) != 0 {
		out.Deps = nil
	}
	if len(state.StoreDeps) != 0 {
		out.StoreDeps = nil
	}
	if len(state.Fields) != 0 {
		fieldsID := regionRefFieldsIdentity(state.Fields)
		if fieldsID != 0 {
			if _, ok := seen[fieldsID]; ok {
				out.Fields = nil
				if !hasRegionProvenance(out) {
					return regionRefState{}, false, false
				}
				out.PackedStoreSummaryKnown = false
				out.ParamOnlySummary = true
				return withPackedStoreProvenanceSummary(out), true, false
			}
			seen[fieldsID] = struct{}{}
			defer delete(seen, fieldsID)
		}
		fieldsCloned := false
		for name, fieldState := range state.Fields {
			filtered, ok, unchanged := abstractParamOnlyRegionRefStateWithSeen(fieldState, seen)
			if ok && unchanged {
				continue
			}
			if !fieldsCloned {
				out.Fields = cloneRegionRefFields(state.Fields)
				fieldsCloned = true
			}
			changed = true
			if !ok {
				delete(out.Fields, name)
				continue
			}
			out.Fields[name] = filtered
		}
		if fieldsCloned && len(out.Fields) == 0 {
			out.Fields = nil
		}
	}
	if !hasRegionProvenance(out) {
		return regionRefState{}, false, false
	}
	if !changed {
		return state, true, true
	}
	out.PackedStoreSummaryKnown = false
	out.ParamOnlySummary = true
	return withPackedStoreProvenanceSummary(out), true, false
}

func instantiateReturnProvenanceArgsOnly(argStates []regionRefState) (regionRefState, bool) {
	if len(argStates) == 1 {
		if !hasRegionProvenance(argStates[0]) {
			return regionRefState{}, false
		}
		return cloneRegionRefState(argStates[0]), true
	}
	instantiated := regionRefState{}
	if mergedArgs, ok := mergeRegionRefStates(argStates...); ok {
		instantiated = mergedArgs
	}
	if !hasRegionProvenance(instantiated) {
		return regionRefState{}, false
	}
	instantiated.PackedStoreSummaryKnown = false
	return withPackedStoreProvenanceSummary(instantiated), true
}

type instantiateReturnProvenanceArgResult struct {
	state    regionRefState
	ok       bool
	computed bool
}

type instantiateReturnProvenanceContext struct {
	seen      map[uintptr]struct{}
	argStates map[int]instantiateReturnProvenanceArgResult
	// The instantiated fields of each field table, by its identity. States share their tables:
	// the summary of functions that call each other can have millions of paths to a few hundred
	// tables.
	fields map[uintptr]map[string]regionRefState
	// How often a table was met inside itself. What lies above such a place depends on the way
	// there, and is not remembered.
	cuts int
}

func (a *Analyzer) instantiateReturnProvenance(state regionRefState, args []ast.Expr) (regionRefState, bool) {
	return a.instantiateReturnProvenanceWithContext(state, args, &instantiateReturnProvenanceContext{
		seen:      map[uintptr]struct{}{},
		argStates: map[int]instantiateReturnProvenanceArgResult{},
		fields:    map[uintptr]map[string]regionRefState{},
	})
}

func (a *Analyzer) instantiateReturnProvenanceArgState(index int, args []ast.Expr, ctx *instantiateReturnProvenanceContext) (regionRefState, bool) {
	if index < 0 || index >= len(args) {
		return regionRefState{}, false
	}
	if ctx != nil {
		if cached, ok := ctx.argStates[index]; ok && cached.computed {
			return cached.state, cached.ok
		}
	}
	argState, ok := a.regionRefStateForExpr(args[index])
	if !ok || !hasRegionProvenance(argState) {
		// A region-less container binding (`xs: darray[u8]` in an inferred auto region) carries its
		// region on its type, not in a provenance state. A callee result that borrows the argument's
		// buffer still dies with that region.
		if state, typeOK := a.containerRegionDependency(a.exprType(stripAddrOfParens(args[index]))); typeOK {
			argState, ok = state, true
		} else if state, paramOK := a.paramRootRegionDependency(stripAddrOfParens(args[index])); paramOK && (isBufferOwningType(a.exprType(stripAddrOfParens(args[index]))) || structOwnsRegionlessBuffers(stripRefForBounds(a.exprType(stripAddrOfParens(args[index]))))) {
			// The same region-less container reached as one of our own parameters: the
			// result borrows the caller's argument.
			argState, ok = state, true
		}
	}
	if ctx != nil {
		ctx.argStates[index] = instantiateReturnProvenanceArgResult{state: argState, ok: ok, computed: true}
	}
	return argState, ok
}

func (a *Analyzer) instantiateReturnProvenanceWithContext(state regionRefState, args []ast.Expr, ctx *instantiateReturnProvenanceContext) (regionRefState, bool) {
	if !hasRegionProvenance(state) {
		return regionRefState{}, false
	}
	if state.ParamOnlySummary {
		if index, ok := singleRegionParamDepIndex(state); ok {
			argState, argOK := a.instantiateReturnProvenanceArgState(index, args, ctx)
			if argOK && argState.ParamOnlySummary && sameRegionFieldKeys(state.Fields, argState.Fields) {
				// The result is shaped like the argument: it is the argument's provenance. A
				// result that holds the argument as a part (a tuple, a struct) is not.
				return cloneRegionRefState(argState), true
			}
		}
	}
	var argStates []regionRefState
	forEachRegionParamDep(state, func(index int) {
		argState, ok := a.instantiateReturnProvenanceArgState(index, args, ctx)
		if !ok {
			return
		}
		argStates = append(argStates, argState)
	})
	fieldStates, cut := a.instantiateReturnProvenanceFields(state.Fields, args, ctx)
	if cut {
		return instantiateReturnProvenanceArgsOnly(argStates)
	}
	if len(fieldStates) != 0 {
		return mergeRegionRefStatesWithExplicitFields(argStates, fieldStates)
	}
	return instantiateReturnProvenanceArgsOnly(argStates)
}

// instantiateReturnProvenanceFields instantiates a field table, once for each table. It reports
// a table that is met inside itself, which has no fields to give there.
func (a *Analyzer) instantiateReturnProvenanceFields(fields map[string]regionRefState, args []ast.Expr, ctx *instantiateReturnProvenanceContext) (map[string]regionRefState, bool) {
	if len(fields) == 0 {
		return nil, false
	}
	identity := regionRefFieldsIdentity(fields)
	if _, inside := ctx.seen[identity]; inside {
		ctx.cuts++
		return nil, true
	}
	if known, ok := ctx.fields[identity]; ok {
		return known, false
	}
	if !a.summaryWork.spend() {
		return nil, false
	}
	ctx.seen[identity] = struct{}{}
	defer delete(ctx.seen, identity)
	cutsBefore := ctx.cuts
	var instantiated map[string]regionRefState
	for name, field := range fields {
		state, ok := a.instantiateReturnProvenanceWithContext(field, args, ctx)
		if !ok {
			continue
		}
		if instantiated == nil {
			instantiated = map[string]regionRefState{}
		}
		instantiated[name] = state
	}
	if ctx.cuts == cutsBefore {
		ctx.fields[identity] = instantiated
	}
	return instantiated, false
}

func firstLiveRegionDependency(state regionRefState) (*Symbol, regionDependencyState, bool) {
	for _, region := range sortedSymbolKeys(state.Deps) { // map: sort so the chosen region is stable
		dep := state.Deps[region]
		if dep.Valid && !isProgramRegionSymbol(region) {
			return region, dep, true
		}
	}
	return nil, regionDependencyState{}, false
}

// isProgramRegionSymbol: a program-lived region (docs/128) is never freed, so a
// dependency on it is never a live local region that a return or thread hand-off outlives.
func isProgramRegionSymbol(region *Symbol) bool {
	if region == nil {
		return false
	}
	_, program := region.Node.(*ast.GlobalRegionDecl)
	return program
}

func invalidateRegionDependencyInState(state regionRefState, region *Symbol, predicate func(regionDependencyState) bool, reason string) (regionRefState, bool) {
	changed := false
	depsCloned := false
	fieldsCloned := false
	if region != nil {
		if dep, ok := state.Deps[region]; ok && dep.Valid {
			if predicate == nil || predicate(dep) {
				if !depsCloned {
					state.Deps = cloneRegionDependencyStates(state.Deps)
					depsCloned = true
				}
				dep.Valid = false
				dep.InvalidatedBy = reason
				state.Deps[region] = dep
				changed = true
			}
		}
	}
	if len(state.Fields) != 0 {
		for name, fieldState := range state.Fields {
			nextField, fieldChanged := invalidateRegionDependencyInState(fieldState, region, predicate, reason)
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
	}
	if changed {
		state.PackedStoreSummaryKnown = false
		state = withPackedStoreProvenanceSummary(state)
	}
	return state, changed
}

// rebaseRegionDependencyInState re-keys every dependency on `from` to instead
// name `to` at generation `gen`, recursing through fields. It is the transfer
// counterpart of invalidateRegionDependencyInState: where invalidation marks a
// region's provenance dead, rebasing moves it onto a longer-lived region. This
// is the shared static substrate for `promote` (re-keys a value's backing) and
// `adopt` (re-keys a whole child region onto its parent). Clone-on-write: the
// input state is never mutated. Returns the rewritten state and whether
// anything changed.
func rebaseRegionDependencyInState(state regionRefState, from, to *Symbol, gen int) (regionRefState, bool) {
	if from == nil || to == nil || from == to {
		return state, false
	}
	changed := false
	if dep, ok := state.Deps[from]; ok {
		state.Deps = cloneRegionDependencyStates(state.Deps)
		delete(state.Deps, from)
		dep.Generation = gen
		if existing, ok := state.Deps[to]; ok {
			// Value already depended on `to`: keep it live if either side is.
			dep.Valid = dep.Valid || existing.Valid
			if !dep.Valid && existing.InvalidatedBy != "" {
				dep.InvalidatedBy = existing.InvalidatedBy
			}
		}
		state.Deps[to] = dep
		changed = true
	}
	if len(state.Fields) != 0 {
		fieldsCloned := false
		for name, fieldState := range state.Fields {
			nextField, fieldChanged := rebaseRegionDependencyInState(fieldState, from, to, gen)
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
	}
	if changed {
		state.PackedStoreSummaryKnown = false
		state = withPackedStoreProvenanceSummary(state)
	}
	return state, changed
}

func firstNonShareablePackedStoreDependency(state regionRefState) (*Symbol, packedStoreDependencyState, bool) {
	for _, store := range sortedSymbolKeys(state.StoreDeps) { // map: sort so the reported store is stable
		dep := state.StoreDeps[store]
		if dep.Type == nil || !IsFrozenPackedEnumStoreType(dep.Type) {
			return store, dep, true
		}
	}
	for _, fieldName := range slices.Sorted(maps.Keys(state.Fields)) { // map: sort so the reported field is stable
		fieldState := state.Fields[fieldName]
		if store, dep, ok := firstNonShareablePackedStoreDependency(fieldState); ok {
			return store, dep, true
		}
	}
	return nil, packedStoreDependencyState{}, false
}

func hasPackedStoreDependencies(state regionRefState) bool {
	if len(state.StoreDeps) != 0 {
		return true
	}
	for _, fieldState := range state.Fields {
		if hasPackedStoreDependencies(fieldState) {
			return true
		}
	}
	return false
}

func stripAddrOfParens(expr ast.Expr) ast.Expr {
	for {
		switch n := expr.(type) {
		case *ast.ParenExpr:
			expr = n.Inner
		case *ast.AddrOfExpr:
			expr = n.Operand
		default:
			return expr
		}
	}
}

// sameRegionFieldKeys reports whether two provenance states tell apart the same parts.
func sameRegionFieldKeys(left, right map[string]regionRefState) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if _, ok := right[key]; !ok {
			return false
		}
	}
	return true
}
