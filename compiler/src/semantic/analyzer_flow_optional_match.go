package semantic

import "elisacore/src/ast"

func isNullMatchPattern(pattern ast.MatchPattern) bool {
	literal, ok := pattern.(*ast.MatchLiteralPattern)
	if !ok || literal == nil {
		return false
	}
	_, ok = literal.Value.(*ast.NullLit)
	return ok
}

func (a *Analyzer) analyzeOptionalMatchStmt(stmt *ast.MatchStmt, optionalType *OptionalType) {
	if stmt.Store != nil {
		a.errorf(stmt.Store.Pos(), "optional match does not take an in-store clause")
	}
	baselineCloned := false
	var baselineAffine map[affineValueKey]affineValueState
	var baselineBorrowedOwnerRefs map[*Symbol]borrowedOwnerRefState
	var baselineFunctionValues map[*Symbol]*FuncType
	var baselineSpecializedValueTypes map[*Symbol]Type
	cloneBaseline := func() {
		if baselineCloned {
			return
		}
		baselineAffine = a.cloneAffineValueStates()
		baselineBorrowedOwnerRefs = a.cloneBorrowedOwnerRefBindings()
		baselineFunctionValues = a.cloneFunctionValueBindings()
		baselineSpecializedValueTypes = a.cloneSpecializedValueTypeBindings()
		baselineCloned = true
	}
	var mergedAffine map[affineValueKey]affineValueState
	var mergedBorrowedOwnerRefs map[*Symbol]borrowedOwnerRefState
	var mergedFunctionValues map[*Symbol]*FuncType
	var mergedSpecializedValueTypes map[*Symbol]Type
	hasFallthrough := false
	hasNull := false
	hasPayloadWildcard := false
	for i, arm := range stmt.Arms {
		scope := NewScope(a.currentScope)
		if isNullMatchPattern(arm.Pattern) {
			// docs/122 §5.1: a guarded arm can fail, so it never discharges coverage.
			if arm.Guard == nil {
				hasNull = true
			}
		} else {
			if _, ok := arm.Pattern.(*ast.MatchWildcardPattern); ok {
				if i != len(stmt.Arms)-1 {
					a.errorf(arm.Pattern.Pos(), "wildcard match arm must be the final arm")
				}
				if arm.Guard == nil {
					hasPayloadWildcard = true
				}
			}
			a.analyzeOptionalPayloadPattern(arm.Pattern, optionalType, stmt.Value, scope)
		}
		a.analyzeMatchArmGuard(arm.Guard, scope)
		armSnapshot := a.analyzeBlockWithAffineClone(arm.Body, scope)
		if !blockDefinitelyExits(arm.Body) {
			if !hasFallthrough {
				mergedAffine = armSnapshot.Affine
				mergedBorrowedOwnerRefs = armSnapshot.BorrowedOwnerRefs
				mergedFunctionValues = armSnapshot.FunctionValues
				mergedSpecializedValueTypes = armSnapshot.SpecializedValueTypes
				hasFallthrough = true
			} else {
				mergedAffine = mergeAffineValueStates(mergedAffine, armSnapshot.Affine)
				mergedBorrowedOwnerRefs = mergeBorrowedOwnerRefBindings(mergedBorrowedOwnerRefs, armSnapshot.BorrowedOwnerRefs)
				mergedFunctionValues = a.mergeFunctionValueBindings(mergedFunctionValues, armSnapshot.FunctionValues)
				mergedSpecializedValueTypes = a.mergeSpecializedValueTypeBindings(mergedSpecializedValueTypes, armSnapshot.SpecializedValueTypes)
			}
		}
	}
	if !hasNull || !hasPayloadWildcard {
		cloneBaseline()
		if !hasFallthrough {
			mergedAffine = baselineAffine
			mergedBorrowedOwnerRefs = baselineBorrowedOwnerRefs
			mergedFunctionValues = baselineFunctionValues
			mergedSpecializedValueTypes = baselineSpecializedValueTypes
		} else {
			mergedAffine = mergeAffineValueStates(mergedAffine, baselineAffine)
			mergedBorrowedOwnerRefs = mergeBorrowedOwnerRefBindings(mergedBorrowedOwnerRefs, baselineBorrowedOwnerRefs)
			mergedFunctionValues = a.mergeFunctionValueBindings(mergedFunctionValues, baselineFunctionValues)
			mergedSpecializedValueTypes = a.mergeSpecializedValueTypeBindings(mergedSpecializedValueTypes, baselineSpecializedValueTypes)
		}
	}
	a.currentAffineValues = mergedAffine
	a.currentBorrowedOwnerRefs = mergedBorrowedOwnerRefs
	a.currentFunctionValues = mergedFunctionValues
	a.currentSpecializedValueTypes = mergedSpecializedValueTypes
}

func (a *Analyzer) analyzeOptionalMatchExpr(expr *ast.MatchExpr, optionalType *OptionalType) Type {
	if expr.Store != nil {
		a.errorf(expr.Store.Pos(), "optional match does not take an in-store clause")
	}
	resultType := Type(nil)
	baselineCloned := false
	var baselineAffine map[affineValueKey]affineValueState
	var baselineBorrowedOwnerRefs map[*Symbol]borrowedOwnerRefState
	var baselineFunctionValues map[*Symbol]*FuncType
	var baselineSpecializedValueTypes map[*Symbol]Type
	cloneBaseline := func() {
		if baselineCloned {
			return
		}
		baselineAffine = a.cloneAffineValueStates()
		baselineBorrowedOwnerRefs = a.cloneBorrowedOwnerRefBindings()
		baselineFunctionValues = a.cloneFunctionValueBindings()
		baselineSpecializedValueTypes = a.cloneSpecializedValueTypeBindings()
		baselineCloned = true
	}
	var mergedAffine map[affineValueKey]affineValueState
	var mergedBorrowedOwnerRefs map[*Symbol]borrowedOwnerRefState
	var mergedFunctionValues map[*Symbol]*FuncType
	var mergedSpecializedValueTypes map[*Symbol]Type
	hasFallthrough := false
	hasNull := false
	hasPayloadWildcard := false
	hasWildcard := false
	hasPayloadCatchAll := false
	for i, arm := range expr.Arms {
		scope := NewScope(a.currentScope)
		if isNullMatchPattern(arm.Pattern) {
			// docs/122 §5.1: a guarded arm can fail, so it never discharges coverage.
			if arm.Guard == nil {
				hasNull = true
			}
		} else {
			if _, ok := arm.Pattern.(*ast.MatchWildcardPattern); ok {
				if i != len(expr.Arms)-1 {
					a.errorf(arm.Pattern.Pos(), "wildcard match arm must be the final arm")
				}
				if arm.Guard == nil {
					hasPayloadWildcard = true
					hasWildcard = true
				}
			}
			if _, ok := arm.Pattern.(*ast.MatchBindPattern); ok && arm.Guard == nil {
				hasPayloadCatchAll = true
			}
			a.analyzeOptionalPayloadPattern(arm.Pattern, optionalType, expr.Value, scope)
		}
		a.analyzeMatchArmGuard(arm.Guard, scope)
		armType, armSnapshot := a.analyzeMatchExprArmBodyWithAffineSnapshot(arm.Body, scope)
		if !blockDefinitelyExits(arm.Body) {
			if !hasFallthrough {
				mergedAffine = armSnapshot.Affine
				mergedBorrowedOwnerRefs = armSnapshot.BorrowedOwnerRefs
				mergedFunctionValues = armSnapshot.FunctionValues
				mergedSpecializedValueTypes = armSnapshot.SpecializedValueTypes
				hasFallthrough = true
			} else {
				mergedAffine = mergeAffineValueStates(mergedAffine, armSnapshot.Affine)
				mergedBorrowedOwnerRefs = mergeBorrowedOwnerRefBindings(mergedBorrowedOwnerRefs, armSnapshot.BorrowedOwnerRefs)
				mergedFunctionValues = a.mergeFunctionValueBindings(mergedFunctionValues, armSnapshot.FunctionValues)
				mergedSpecializedValueTypes = a.mergeSpecializedValueTypeBindings(mergedSpecializedValueTypes, armSnapshot.SpecializedValueTypes)
			}
		}
		if resultType == nil {
			resultType = armType
			continue
		}
		merged := a.mergeMatchExprArmTypes(resultType, armType, expr.Arms, i)
		if IsInvalidType(merged) {
			a.errorf(arm.Position, "match expression arms are incompatible: %s and %s", resultType, armType)
			resultType = invalidType
			continue
		}
		resultType = merged
	}
	// A value must exist on every path: `_` covers absence too (docs/122 §4), and
	// null plus an unguarded binder covers both halves. Anything else is a hole.
	if !hasWildcard && !(hasNull && (hasPayloadWildcard || hasPayloadCatchAll)) {
		a.errorf(expr.Pos(), "non-exhaustive match expression over %s; add a null arm and a catch-all payload arm, or a final `_`", optionalType)
	}
	if !hasWildcard && (!hasNull || !hasPayloadWildcard) {
		cloneBaseline()
		if !hasFallthrough {
			mergedAffine = baselineAffine
			mergedBorrowedOwnerRefs = baselineBorrowedOwnerRefs
			mergedFunctionValues = baselineFunctionValues
			mergedSpecializedValueTypes = baselineSpecializedValueTypes
		} else {
			mergedAffine = mergeAffineValueStates(mergedAffine, baselineAffine)
			mergedBorrowedOwnerRefs = mergeBorrowedOwnerRefBindings(mergedBorrowedOwnerRefs, baselineBorrowedOwnerRefs)
			mergedFunctionValues = a.mergeFunctionValueBindings(mergedFunctionValues, baselineFunctionValues)
			mergedSpecializedValueTypes = a.mergeSpecializedValueTypeBindings(mergedSpecializedValueTypes, baselineSpecializedValueTypes)
		}
	}
	a.currentAffineValues = mergedAffine
	a.currentBorrowedOwnerRefs = mergedBorrowedOwnerRefs
	a.currentFunctionValues = mergedFunctionValues
	a.currentSpecializedValueTypes = mergedSpecializedValueTypes
	if resultType == nil {
		return neverType
	}
	return resultType
}

// analyzeOptionalPayloadPattern analyzes an arm's pattern against the payload of the examined
// optional. The payload has no expression of its own, so the names the pattern binds record
// the optional they were taken from.
func (a *Analyzer) analyzeOptionalPayloadPattern(pattern ast.MatchPattern, optionalType *OptionalType, examined ast.Expr, scope *Scope) {
	a.analyzeNestedMatchPattern(pattern, optionalType.Value, nil, scope)
	for _, name := range patternBoundNames(pattern) {
		if sym := scope.Symbols[name]; sym != nil && sym.TakenFrom == nil {
			sym.TakenFrom = examined
		}
	}
}
