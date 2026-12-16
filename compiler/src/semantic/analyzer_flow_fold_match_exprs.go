package semantic

import (
	"elisacore/src/ast"
)

func (a *Analyzer) analyzeFoldExpr(expr *ast.FoldExpr) Type {
	return a.analyzeFoldExprWithExpected(expr, nil)
}

func (a *Analyzer) analyzeFoldExprWithExpected(expr *ast.FoldExpr, expected Type) Type {
	if expr != nil && expr.Keyword == "rewrite" {
		if _, ok := sequenceRewriteTargetTypeExpr(expr.Root); ok {
			return a.analyzeSequenceRewriteExprWithExpected(expr, expected)
		}
	}
	a.analyzeExpr(expr.Value)
	for _, arm := range expr.Arms {
		a.analyzeMatchExprArmBody(arm.Body, NewScope(a.currentScope))
	}
	a.errorf(expr.Pos(), "fold/visit expressions require a tree type (docs/81: tree construct has been removed)")
	return invalidType
}

func (a *Analyzer) analyzeEnumMatchExpr(expr *ast.MatchExpr, valueType Type, enumType *EnumType) Type {
	a.validateMatchStore(expr.Pos(), expr.Value, valueType, enumType, expr.Store)
	covered := map[string]bool{}
	hasWildcard := false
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
	priorPatterns := make([]ast.MatchPattern, 0, len(expr.Arms))
	for i, arm := range expr.Arms {
		if a.matchPatternShadowedByPrevious(arm.Pattern, enumType, priorPatterns) {
			a.errorf(arm.Position, "match arm %q is unreachable because an earlier arm already matches it", matchPatternSummary(arm.Pattern))
		}
		scope := NewScope(a.currentScope)
		armType, armSnapshot := a.analyzeMatchExprArmWithAffineSnapshot(arm.Body, scope, func() {
			a.markAffineScrutinee(expr.Value, valueType)
			if a.analyzeTopLevelMatchPattern(arm.Pattern, enumType, expr.Value, scope, i, len(expr.Arms), matchArmCoverageSink(arm.Guard, covered)) && arm.Guard == nil {
				hasWildcard = true
			}
			a.analyzeMatchArmGuard(arm.Guard, scope)
			a.bindPackedVariantViewAliasForBody(arm.Pattern, enumType, expr.Value, arm.Body, scope)
			a.takeApartMatchedOwner(arm.Pattern, enumType, expr.Value, priorPatterns, scope)
		})
		a.consumeAffineScrutinee(expr.Value, arm.Body, armSnapshot.Affine, "match over affine enum")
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
		// A guarded arm can fail at runtime, so it never shadows later arms.
		if arm.Guard == nil {
			priorPatterns = append(priorPatterns, arm.Pattern)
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
	if !a.matchCoversAllVariants(enumType, covered, hasWildcard) {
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
	a.reportNonExhaustiveMatch(expr.Pos(), enumType, covered, hasWildcard)
	if resultType == nil {
		return neverType
	}
	return resultType
}

// mergeMatchExprArmTypes merges a match-expression's accumulated result type with the
// next arm's type. On top of the plain MergeTypes lattice it adapts STRING-LITERAL
// arms to a string-view result, in either arm order:
//
//	s: sview = match k:
//	    1: "one"        # static u8& literal arm — adapts to sview
//	    _: v            # sview
//
// This mirrors the contextual ternary (`s: sview = "lit" if c else v`, which adapts
// literal branches via contextualStringLiteralType); without it, expression-form match
// rejects the mix that its statement/ternary equivalents accept. Only LITERAL-tailed
// arms adapt — a non-literal `static u8&` value (a static byte-ref binding) has no
// knowable length, so it stays incompatible, exactly as in the ternary. The backend
// needs no change: each arm body is emitted with the merged type as its expected type,
// which triggers the same literal→view lowering as a typed declaration.
func (a *Analyzer) mergeMatchExprArmTypes(resultType, armType Type, arms []ast.MatchArm, index int) Type {
	merged := MergeTypes(resultType, armType)
	if !IsInvalidType(merged) {
		return merged
	}
	// docs/77: widening is free, so arms naming different refinements of one sealed
	// hierarchy merge to their LOWEST COMMON ANCESTOR (`MouseEvent.Move` and
	// `Event.Quit` yield `Event`). The bits are identical — an upcast is a typed
	// no-op — so this needs nothing from the backend.
	if merged := mergeHierarchyEnumArmTypes(resultType, armType); merged != nil {
		return merged
	}
	if isStringViewType(resultType) && isStaticStringLiteralRefType(armType) && matchArmTailIsStringLiteral(arms[index].Body) {
		return resultType
	}
	if isStaticStringLiteralRefType(resultType) && isStringViewType(armType) && matchArmTailsAllStringLiterals(arms[:index]) {
		return armType
	}
	// Tuple-yielding arms: adapt string-literal FIELDS to a string-view field, so a
	// multi-output classifier merges: `is_x, name = match k: 1: true, "one"; _: false, v`.
	// Same literal-only rule per field, consulting the arm tail's TupleExpr elements.
	if rt, ok := resultType.(*TupleType); ok {
		if at, ok := armType.(*TupleType); ok && len(rt.Fields) == len(at.Fields) {
			fields := make([]TupleField, len(rt.Fields))
			for i := range rt.Fields {
				fm := MergeTypes(rt.Fields[i].Type, at.Fields[i].Type)
				if IsInvalidType(fm) {
					switch {
					case isStringViewType(rt.Fields[i].Type) && isStaticStringLiteralRefType(at.Fields[i].Type) && matchArmTupleElemIsStringLiteral(arms[index].Body, i):
						fm = rt.Fields[i].Type
					case isStaticStringLiteralRefType(rt.Fields[i].Type) && isStringViewType(at.Fields[i].Type) && matchArmTupleElemsAllStringLiterals(arms[:index], i):
						fm = at.Fields[i].Type
					default:
						return invalidType
					}
				}
				name := rt.Fields[i].Name
				if name == "" {
					name = at.Fields[i].Name
				}
				fields[i] = TupleField{Name: name, Type: fm}
			}
			return &TupleType{Fields: fields}
		}
	}
	return invalidType
}

// matchArmTupleElemIsStringLiteral reports whether an arm body's value is a TupleExpr
// whose i-th element is a bare string literal.
func matchArmTupleElemIsStringLiteral(body []ast.Stmt, i int) bool {
	if len(body) == 0 {
		return false
	}
	exprStmt, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok || exprStmt == nil {
		return false
	}
	tup, ok := exprStmt.Expr.(*ast.TupleExpr)
	if !ok || tup == nil || i >= len(tup.Elems) {
		return false
	}
	_, ok = tup.Elems[i].(*ast.StringLit)
	return ok
}

// matchArmTupleElemsAllStringLiterals reports whether EVERY given arm yields a tuple
// whose i-th element is a bare string literal.
func matchArmTupleElemsAllStringLiterals(arms []ast.MatchArm, i int) bool {
	for _, arm := range arms {
		if !matchArmTupleElemIsStringLiteral(arm.Body, i) {
			return false
		}
	}
	return len(arms) > 0
}

// isStaticStringLiteralRefType reports the TYPE a string literal carries:
// `static u8&` (RefType{Elem: u8, Storage: static}).
func isStaticStringLiteralRefType(t Type) bool {
	ref, ok := t.(*RefType)
	if !ok || ref == nil || ref.Storage != RefStorageStatic {
		return false
	}
	elem, ok := ref.Elem.(*BuiltinType)
	return ok && elem != nil && elem.Name == "u8"
}

// matchArmTailIsStringLiteral reports whether an arm body's value expression is a
// bare string literal (the only static-u8& shape the literal→view adaptation covers).
func matchArmTailIsStringLiteral(body []ast.Stmt) bool {
	if len(body) == 0 {
		return false
	}
	exprStmt, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok || exprStmt == nil {
		return false
	}
	_, ok = exprStmt.Expr.(*ast.StringLit)
	return ok
}

// matchArmTailsAllStringLiterals reports whether EVERY given arm yields a bare string
// literal — required before adapting an accumulated static-u8& result to a view (the
// accumulated type alone cannot distinguish literal arms from static byte-ref arms).
func matchArmTailsAllStringLiterals(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if !matchArmTailIsStringLiteral(arm.Body) {
			return false
		}
	}
	return len(arms) > 0
}

// analyzeContextualMatchExpr analyzes a match/when expression in a position that supplies
// an expected type (a return, a typed binding). It runs the normal bottom-up analysis,
// then adapts the ALL-STRING-LITERAL case: when every arm yields a bare literal, the join
// is `static u8&` (no arm supplies a view for mergeMatchExprArmTypes to adapt toward), so
// a `def f(...) -> sview: return when k: 0 -> "a"; _ -> ""` was rejected even though the
// same table with one `sview` arm is accepted. The expected string-carrier type supplies
// the missing target: each arm literal is re-recorded at the expected type (so the backend
// applies the same literal→view lowering a typed declaration triggers), and so is the whole
// expression. Non-string or mixed tables fall through with their normal bottom-up type.
func (a *Analyzer) analyzeContextualMatchExpr(expr *ast.MatchExpr, expected Type) Type {
	// analyzeMatchExpr is called directly (not via analyzeExpr), so its deferred
	// exprTypes recording is bypassed — every return below must record the expr type
	// itself, or the backend's match-expr phi is left untyped.
	result := a.analyzeMatchExpr(expr)
	a.checkBranchLiterals(expr, expected)
	if isStaticStringLiteralRefType(result) && matchArmTailsAllStringLiteralTrees(expr.Arms) {
		if contextualExpected, ok := contextualStringLiteralType(expected); ok {
			for _, arm := range expr.Arms {
				a.recordStringLiteralTreeType(matchArmTailExpr(arm.Body), contextualExpected)
			}
			a.recordAnalyzedExprType(expr, contextualExpected)
			return contextualExpected
		}
	}
	if adapted, ok := a.adaptStringLiteralTupleArms(expr, result, expected); ok {
		a.recordAnalyzedExprType(expr, adapted)
		return adapted
	}
	a.recordAnalyzedExprType(expr, result)
	return result
}

// adaptStringLiteralTupleArms is the tuple-yielding form of the all-literal adaptation:
// `conversion: (prefix: sview, suffix: sview) = when t: "a" -> ("x", "y"); _ -> ("", "")`.
// Every arm yields a TupleExpr, so each `static u8&` field is a column of literal trees
// with no view arm for mergeMatchExprArmTypes to adapt toward; the expected tuple's
// string-carrier field supplies the target. A field is adapted only when EVERY arm's
// element at that position is a literal tree; other fields keep their merged type.
func (a *Analyzer) adaptStringLiteralTupleArms(expr *ast.MatchExpr, result Type, expected Type) (Type, bool) {
	resultTuple, ok := result.(*TupleType)
	if !ok || resultTuple == nil || expected == nil || len(expr.Arms) == 0 {
		return nil, false
	}
	expectedTuple, ok := StripAggregateStateType(expected).(*TupleType)
	if !ok || expectedTuple == nil || len(expectedTuple.Fields) != len(resultTuple.Fields) {
		return nil, false
	}
	tails := make([]*ast.TupleExpr, len(expr.Arms))
	for i, arm := range expr.Arms {
		tuple, ok := matchArmTailExpr(arm.Body).(*ast.TupleExpr)
		if !ok || tuple == nil || len(tuple.Elems) != len(resultTuple.Fields) {
			return nil, false
		}
		tails[i] = tuple
	}
	fields := make([]TupleField, len(resultTuple.Fields))
	changed := false
	for i, field := range resultTuple.Fields {
		fields[i] = field
		if !isStaticStringLiteralRefType(field.Type) {
			continue
		}
		target, ok := contextualStringLiteralType(expectedTuple.Fields[i].Type)
		if !ok {
			continue
		}
		allLiteral := true
		for _, tuple := range tails {
			if !isStringLiteralTree(tuple.Elems[i]) {
				allLiteral = false
				break
			}
		}
		if !allLiteral {
			continue
		}
		for _, tuple := range tails {
			a.recordStringLiteralTreeType(tuple.Elems[i], target)
		}
		fields[i] = TupleField{Name: field.Name, Type: target}
		changed = true
	}
	if !changed {
		return nil, false
	}
	adapted := &TupleType{Fields: fields}
	for _, tuple := range tails {
		a.recordAnalyzedExprType(tuple, adapted)
	}
	return adapted, true
}

// matchArmTailExpr returns an arm body's tail value expression, or nil.
func matchArmTailExpr(body []ast.Stmt) ast.Expr {
	if len(body) == 0 {
		return nil
	}
	exprStmt, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok || exprStmt == nil {
		return nil
	}
	return exprStmt.Expr
}

// isStringLiteralTree reports whether expr is a bare string literal, or a value-if
// (`"a" if c else "b"`, nested) whose every leaf is one. Such a tree has no view-typed
// leaf, so its bottom-up type is `static u8&` exactly like a bare literal, and an
// expected string-carrier type adapts every leaf the same way.
func isStringLiteralTree(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.StringLit:
		return n != nil
	case *ast.TernaryExpr:
		return n != nil && isStringLiteralTree(n.Value) && isStringLiteralTree(n.Alt)
	case *ast.ParenExpr:
		return n != nil && isStringLiteralTree(n.Inner)
	}
	return false
}

// matchArmTailsAllStringLiteralTrees is matchArmTailsAllStringLiterals widened to
// value-if trees of literals (`1 -> "a" if e else "b"`).
func matchArmTailsAllStringLiteralTrees(arms []ast.MatchArm) bool {
	for _, arm := range arms {
		if !isStringLiteralTree(matchArmTailExpr(arm.Body)) {
			return false
		}
	}
	return len(arms) > 0
}

// recordStringLiteralTreeType re-records every node of a string-literal tree at the
// contextual type, so the backend lowers each leaf literal (and each value-if join) to
// the view exactly as a typed declaration would.
func (a *Analyzer) recordStringLiteralTreeType(expr ast.Expr, t Type) {
	switch n := expr.(type) {
	case *ast.StringLit:
		a.recordAnalyzedExprType(n, t)
	case *ast.TernaryExpr:
		a.recordStringLiteralTreeType(n.Value, t)
		a.recordStringLiteralTreeType(n.Alt, t)
		a.recordAnalyzedExprType(n, t)
	case *ast.ParenExpr:
		a.recordStringLiteralTreeType(n.Inner, t)
		a.recordAnalyzedExprType(n, t)
	}
}

// mergeTernaryBranchTypes is the ternary's literal-aware fallback when MergeTypes
// rejects its branches: a bare string-LITERAL branch adapts to a string-view branch
// (either side), the same rule mergeMatchExprArmTypes applies to match arms. Used by
// the PLAIN ternary path — the contextual path (expected type known) already adapts
// literals via contextualStringLiteralType.
func mergeTernaryBranchTypes(left, right Type, leftExpr, rightExpr ast.Expr) Type {
	if isStringViewType(left) && isStaticStringLiteralRefType(right) && isBareStringLit(rightExpr) {
		return left
	}
	if isStaticStringLiteralRefType(left) && isStringViewType(right) && isBareStringLit(leftExpr) {
		return right
	}
	return invalidType
}

func isBareStringLit(expr ast.Expr) bool {
	_, ok := expr.(*ast.StringLit)
	return ok
}

// mergeHierarchyEnumArmTypes returns the lowest common ancestor of two sealed-hierarchy
// enum types, or nil when they are not both enums of the same hierarchy.
func mergeHierarchyEnumArmTypes(left, right Type) Type {
	leftEnum, leftOK := StripAggregateStateType(left).(*EnumType)
	rightEnum, rightOK := StripAggregateStateType(right).(*EnumType)
	if !leftOK || !rightOK || leftEnum == nil || rightEnum == nil {
		return nil
	}
	if !SameType(leftEnum.Root(), rightEnum.Root()) {
		return nil
	}
	for cursor := leftEnum; cursor != nil; cursor = cursor.Parent {
		if enumDescendsFrom(rightEnum, cursor) {
			return cursor
		}
	}
	return nil
}
