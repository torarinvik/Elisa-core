package semantic

import (
	"slices"
	"strconv"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A name a pattern binds holds a part of the value the pattern examines. Where an expression
// names that part (the payload of a constructor call, a field or element of a named value), the
// name holds what that expression holds. Where none does (the payload of a parameter or of a
// mutable enum, the value of an optional), the name holds the part of the examined value that
// patternStorageFallback and the keys in patternStoragePath lead to: payload, field and element
// keys, as in the region provenance of the examined value.

// enterVariantPayloadPattern steps into a variant payload of the value a pattern examines.
// Call the returned restore after analyzing the payload pattern.
func (a *Analyzer) enterVariantPayloadPattern(value ast.Expr, pattern *ast.MatchVariantPattern, key string) (ast.Expr, func()) {
	var payload ast.Expr
	if value != nil {
		payload, _ = a.resolveMatchVariantPayloadValueExpr(value, pattern, key)
	}
	return a.enterPatternPart(value, payload, key)
}

// enterStructPatternField steps into a field of the value a struct or tuple pattern examines.
func (a *Analyzer) enterStructPatternField(value ast.Expr, pos lexer.Pos, field string) (ast.Expr, func()) {
	var part ast.Expr
	if value != nil {
		part = &ast.FieldExpr{Position: pos, Object: value, Field: field}
	}
	return a.enterPatternPart(value, part, field)
}

// enterListPatternElement steps into an element of the value a list pattern examines.
func (a *Analyzer) enterListPatternElement(value ast.Expr, pos lexer.Pos, index int) (ast.Expr, func()) {
	var part ast.Expr
	if value != nil {
		part = &ast.IndexExpr{Position: pos, Object: value, Index: &ast.IntLit{Position: pos, Value: strconv.Itoa(index)}}
	}
	return a.enterPatternPart(value, part, regionIndexFieldKey(int64(index)))
}

// listPatternRest is the rest of a list pattern's examined value from index on: a view of the
// same storage, which a `...rest` binder holds.
func listPatternRest(value ast.Expr, pos lexer.Pos, index int) ast.Expr {
	if value == nil {
		return nil
	}
	return &ast.SliceExpr{Position: pos, Object: value, Start: &ast.IntLit{Position: pos, Value: strconv.Itoa(index)}}
}

// enterPatternPart makes the names a nested pattern binds hold part, or, where no expression
// names the part, the part of the examined value reached by key.
func (a *Analyzer) enterPatternPart(value, part ast.Expr, key string) (ast.Expr, func()) {
	examined, path := a.patternStorageFallback, a.patternStoragePath
	restore := func() { a.patternStorageFallback, a.patternStoragePath = examined, path }
	switch {
	case part != nil:
		a.patternStorageFallback, a.patternStoragePath = nil, nil
	case value != nil:
		a.patternStorageFallback, a.patternStoragePath = value, []string{key}
	case examined != nil:
		a.patternStoragePath = append(slices.Clip(path), key)
	}
	return part, restore
}

// enterExaminedValue makes the names a pattern binds hold parts of examined, a value no
// expression of the pattern names (the value of an optional a match examines).
func (a *Analyzer) enterExaminedValue(examined ast.Expr) func() {
	saved, path := a.patternStorageFallback, a.patternStoragePath
	a.patternStorageFallback, a.patternStoragePath = examined, nil
	return func() { a.patternStorageFallback, a.patternStoragePath = saved, path }
}

// recordPatternBinding records what a name a pattern binds holds: value, or, where value is nil,
// the part of the examined value the pattern stepped into.
func (a *Analyzer) recordPatternBinding(sym *Symbol, value ast.Expr) {
	if sym == nil {
		return
	}
	a.recordValueBinding(sym, value)
	a.recordBorrowedOwnerRefBinding(sym, value)
	a.recordFunctionValueBinding(sym, value)
	a.recordImmutableSymbolOptimizationFacts(sym, value)
	a.recordRegionRefBinding(sym, value)
	if value != nil {
		if !isScalarValueType(sym.Type) {
			// A scalar is a copy and views no storage.
			a.recordStorageViewBinding(sym, value)
		}
		return
	}
	examined := a.patternStorageFallback
	sym.TakenFrom = examined
	if examined == nil || isScalarValueType(sym.Type) {
		return
	}
	a.recordStorageViewBinding(sym, examined)
	if a.isPackedHandleValue(examined) {
		// The payloads of a packed enum lie in its store, not in the handle examined.
		return
	}
	if state, ok := a.regionRefStateForExpr(examined); ok && hasRegionProvenance(state) {
		a.recordResolvedRegionRefBinding(sym, projectExaminedRegionState(state, a.patternStoragePath))
	}
	if owner, ok := a.borrowedOwnerRefStateForExpr(examined); ok && a.currentBorrowedOwnerRefs != nil {
		if part, ok := projectBorrowedOwnerRefFieldPathState(owner, a.patternStoragePath); ok {
			a.currentBorrowedOwnerRefs[sym] = part
		}
	}
}

// projectExaminedRegionState is the provenance of the part of a value that path leads to, as far
// as the value's provenance tells its parts apart: the whole where it does not.
func projectExaminedRegionState(state regionRefState, path []string) regionRefState {
	for _, key := range path {
		if len(state.Fields) == 0 {
			return state
		}
		part, ok := projectRegionFieldState(state, key)
		if !ok && isRegionIndexFieldKey(key) {
			part, ok = projectRegionIndexKeyState(state, regionAnyIndexFieldKey())
		}
		if !ok {
			// The value's parts are told apart and this one holds no region storage.
			return regionRefState{}
		}
		state = part
	}
	return state
}

// mergeAlternativeBindings gives each name the alternatives of an or-pattern bind, defined in
// scope, what it holds in any alternative: alternatives are scopes in which the others bound it.
func (a *Analyzer) mergeAlternativeBindings(scope *Scope, names []string, alternatives []*Scope) {
	for _, name := range names {
		sym := scope.Symbols[name]
		if sym == nil {
			continue
		}
		regions := []regionRefState{}
		views := []storageViewDependencyState{}
		for _, candidate := range append([]*Scope{scope}, alternatives...) {
			bound := candidate.Symbols[name]
			if bound == nil {
				continue
			}
			if state, ok := a.currentRegionRefs[bound]; ok && hasRegionProvenance(state) {
				regions = append(regions, state)
			}
			if dep, ok := a.currentStorageViewDeps[bound]; ok {
				views = append(views, dep)
			}
		}
		if merged, ok := mergeRegionRefStates(regions...); ok && len(regions) > 1 {
			a.recordResolvedRegionRefBinding(sym, merged)
		}
		if merged, ok := mergeStorageViewDependencies(views...); ok && len(views) > 1 && a.currentStorageViewDeps != nil {
			a.currentStorageViewDeps[sym] = merged
		}
	}
}

// recordEitherTestedPart gives each name an `or` of pattern tests binds, defined in scope, what
// any of the tested values holds: the name holds a part of whichever one matched.
func (a *Analyzer) recordEitherTestedPart(scope *Scope, names []string, condition *ast.BinaryExpr) {
	var tests []*ast.BinaryExpr
	collectOrPatternTests(condition, &tests)
	regions := []regionRefState{}
	views := []storageViewDependencyState{}
	for _, test := range tests {
		_, subject, _, ok := unwrapDirectConditionPattern(test)
		if !ok || subject == nil {
			continue
		}
		if state, ok := a.regionRefStateForExpr(subject); ok && hasRegionProvenance(state) {
			regions = append(regions, state)
		}
		if dep, ok := a.storageViewDependencyForExpr(subject); ok {
			views = append(views, dep)
		}
	}
	region, hasRegion := mergeRegionRefStates(regions...)
	view, hasView := mergeStorageViewDependencies(views...)
	for _, name := range names {
		sym := scope.Symbols[name]
		if sym == nil || isScalarValueType(sym.Type) {
			continue
		}
		if hasRegion && len(regions) != 0 {
			a.recordResolvedRegionRefBinding(sym, region)
		}
		if hasView && a.currentStorageViewDeps != nil {
			a.currentStorageViewDeps[sym] = view
		}
	}
}

// isPackedHandleValue reports whether value is a handle of a packed enum, whose payloads lie in
// the enum's store rather than in the value.
func (a *Analyzer) isPackedHandleValue(value ast.Expr) bool {
	switch examined := StripAggregateStateType(stripRefForBounds(a.exprType(value))).(type) {
	case *EnumType:
		return examined.Packed
	case *PackedVariantViewType:
		return true
	}
	return false
}
