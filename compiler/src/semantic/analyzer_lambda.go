package semantic

import "elisacore/src/ast"

type lambdaCaptureBinding struct {
	name    string
	typ     Type
	mutable bool
}

func unwrapLambdaExpr(expr ast.Expr) (*ast.LambdaExpr, bool) {
	switch n := expr.(type) {
	case *ast.LambdaExpr:
		return n, true
	case *ast.ParenExpr:
		return unwrapLambdaExpr(n.Inner)
	default:
		return nil, false
	}
}

func lambdaHasUntypedParams(expr *ast.LambdaExpr) bool {
	if expr == nil {
		return false
	}
	for _, param := range expr.Params {
		if param.Type == nil {
			return true
		}
	}
	return false
}

func lambdaFuncTypeSkeleton(name string, params []Type, paramNames []string, ret Type) *FuncType {
	return &FuncType{
		Name:                      name,
		Params:                    params,
		ExplicitParamCount:        len(params),
		ExplicitParamNames:        append([]string(nil), paramNames...),
		ExplicitParamDefaultExprs: make([]ast.Expr, len(params)),
		ExplicitParamHasDefault:   make([]bool, len(params)),
		Return:                    ret,
	}
}

func (a *Analyzer) analyzeDirectLambdaCallExpr(call *ast.CallExpr, lambda *ast.LambdaExpr) Type {
	if lambda == nil {
		return invalidType
	}
	paramNames := make([]string, 0, len(lambda.Params))
	for _, param := range lambda.Params {
		paramNames = append(paramNames, param.Name)
	}
	provisional := lambdaFuncTypeSkeleton("lambda", make([]Type, len(lambda.Params)), paramNames, invalidType)
	orderedArgs, ok := a.resolveFunctionCallArgs(call, provisional)
	if !ok {
		return invalidType
	}
	expectedParams := make([]Type, len(lambda.Params))
	for i := range orderedArgs {
		expectedParams[i] = a.analyzeValueExpr(orderedArgs[i], nil)
	}
	expected := lambdaFuncTypeSkeleton("lambda", expectedParams, paramNames, invalidType)
	ft, ok := a.analyzeLambdaExpr(lambda, expected).(*FuncType)
	if !ok {
		return invalidType
	}
	return a.analyzeResolvedCallExpr(call, ft, orderedArgs)
}

// cloneFuncTypeWithReturn returns a shallow copy of fn with its Return replaced.
// Used to strip an opaque error-set-parameter union from a contextual callback
// type before driving lambda return inference (the param is bound from the
// lambda's own inferred error set at the call site instead).
func cloneFuncTypeWithReturn(fn *FuncType, ret Type) *FuncType {
	if fn == nil {
		return nil
	}
	clone := *fn
	clone.Return = ret
	return &clone
}

func (a *Analyzer) analyzeLambdaExpr(expr *ast.LambdaExpr, expected Type) Type {
	restoreProofOwner := a.inheritIndexProofOwner()
	defer restoreProofOwner()
	if expr == nil {
		return invalidType
	}
	expectedFunc, _ := expected.(*FuncType)
	paramTypes := make([]Type, len(expr.Params))
	paramNames := make([]string, 0, len(expr.Params))
	for i, param := range expr.Params {
		paramNames = append(paramNames, param.Name)
		if param.Type != nil {
			paramTypes[i] = a.resolveType(param.Type)
			continue
		}
		if expectedFunc != nil && i < funcTypeExplicitParamCount(expectedFunc) && i < len(expectedFunc.Params) {
			paramTypes[i] = a.cloneTrackedValueType(expectedFunc.Params[i])
			continue
		}
		a.errorf(param.Position, "lambda parameter %q requires an explicit type or contextual function type", param.Name)
		paramTypes[i] = invalidType
	}
	if expectedFunc != nil && funcTypeExplicitParamCount(expectedFunc) != len(paramTypes) {
		a.errorf(expr.Pos(), "lambda expects %d parameters from context, got %d", funcTypeExplicitParamCount(expectedFunc), len(paramTypes))
	}

	// When the contextual callback return is an error union over an opaque
	// error-set PARAMETER (`func(...) -> T error[R]`, R from an `[errorset R]`
	// combinator), the lambda must INFER its own error set so the parameter
	// binds to it at the call site — checking the body against `error[R]` would
	// wrongly reject a concrete `raise`/`try` (R is opaque inside the callee).
	// Drop to the value part as the contextual return; the bare-lambda error
	// inference below then reconstructs `T error[<inferred>]`.
	var inferredErrorReturnValue Type
	if expectedFunc != nil {
		if union, ok := expectedFunc.Return.(*ErrorUnionType); ok && union.Errors != nil && len(union.Errors.Params) != 0 {
			inferredErrorReturnValue = union.Value
			expectedFunc = cloneFuncTypeWithReturn(expectedFunc, union.Value)
		}
	}

	returnType := Type(nil)
	if expr.ReturnType != nil {
		returnType = a.resolveType(expr.ReturnType)
	} else if expectedFunc != nil && expectedFunc.Return != nil && (len(expr.Body) != 0 || expr.BodyExpr != nil) {
		// Contextual return typing: an untyped lambda checked against a known
		// function type adopts that type's return as the contextual expected type
		// for its body. This lets a bare numeric-literal body (`lambda(n) => 5`
		// against `func(i64) -> i64`) infer `i64` rather than the abstract `int`.
		// A wrong-typed body is still caught by the body-vs-return assignability
		// check below (matchReturnType pins the contextual return).
		returnType = a.cloneTrackedValueType(expectedFunc.Return)
	} else if len(expr.Body) != 0 {
		a.errorf(expr.Pos(), "block lambda requires an explicit return type or contextual function type")
		returnType = invalidType
	}

	fnType := lambdaFuncTypeSkeleton("lambda", paramTypes, paramNames, returnType)
	fnType.OwnedParams = ownedParamFlags(expr.Params)
	if expectedFunc != nil {
		fnType.DeclaredPermissionRefs = append([]ast.PermissionRef(nil), expectedFunc.DeclaredPermissionRefs...)
		fnType.DeclaredPermissions = append([]string(nil), expectedFunc.DeclaredPermissions...)
		fnType.PermissionRefs = append([]ast.PermissionRef(nil), expectedFunc.PermissionRefs...)
		fnType.Permissions = append([]string(nil), expectedFunc.Permissions...)
	}

	captures := a.collectLambdaCaptures(expr)
	a.checkOneShotClosureCaptures(expr, captures)
	if a.lambdaInfo == nil {
		a.lambdaInfo = map[*ast.LambdaExpr]*LambdaInfo{}
	}
	a.lambdaInfo[expr] = &LambdaInfo{Captures: captureNames(captures)}
	// A closure that captures a value which still aliases shared mutable state when copied
	// (a non-static reference, a darray/dict/view header) shares it when sent to a thread.
	// Record it on the func type so spawning the closure is rejected as a data race.
	for _, capture := range captures {
		if a.closureCaptureSharesMutableState(capture.typ, map[string]bool{}) {
			fnType.CapturesThreadUnsafe = true
			break
		}
	}
	// A `by par` range-loop body (the `for_indices_par` lowering) runs across disjoint index bands
	// in parallel. Capturing thread-unsafe state — a darray header (which aliases its shared backing
	// buffer), a mutable reference, etc. — would be a data race, exactly as for a directly-spawned
	// closure. Address shared output through a thread-shareable Slice band (`s.set(i, ...)`) instead.
	if expr.ParallelBody && fnType.CapturesThreadUnsafe {
		for _, capture := range captures {
			if a.closureCaptureSharesMutableState(capture.typ, map[string]bool{}) {
				a.errorf(expr.Pos(), "the `by par` loop body shares %q (%s) across the parallel index bands; this aliases shared mutable state and is a data race. Write your own `i`-th slot through a thread-shareable Slice band (e.g. `s.set(i, ...)`) instead of capturing the container directly", capture.name, capture.typ)
			}
		}
	}

	restoreFreshShapes := a.enterLambdaFreshShapeScope(expr, paramTypes)
	defer restoreFreshShapes()
	savedImplicitScopes := a.currentImplicitScopes
	a.currentImplicitScopes = withoutDynamicEffectBindings(savedImplicitScopes)
	defer func() { a.currentImplicitScopes = savedImplicitScopes }()
	savedScope := a.currentScope
	savedReturn := a.currentReturn
	savedFuncDecl := a.currentFuncDecl
	savedFuncType := a.currentFuncType
	savedReturnFreshStatus := a.returnFreshShapeStatus
	savedRegions := a.currentRegions
	savedRegionsBorrowed := a.currentRegionsBorrowed
	savedRegionMarks := a.currentRegionMarks
	savedRegionRefs := a.currentRegionRefs
	savedRegionRefsBorrowed := a.currentRegionRefsBorrowed
	savedAffineValues := a.currentAffineValues
	savedBorrowedOwnerRefs := a.currentBorrowedOwnerRefs
	savedFunctionValues := a.currentFunctionValues
	savedSpecializedValueTypes := a.currentSpecializedValueTypes
	savedValueBindings := a.currentValueBindings
	savedPackedVariantViews := a.currentPackedVariantViews
	savedPackedStores := a.currentPackedStores
	savedPackedStoreResolutions := a.currentPackedStoreResolutions
	savedFunctionPermissions := a.currentFunctionUsedPermissions
	savedFunctionPermissionRefs := a.currentFunctionUsedPermissionRefs
	savedReturnProvenance := a.currentReturnProvenance
	savedReturnBorrowedOwnerRefs := a.currentReturnBorrowedOwnerRefs
	savedConservativeCallWidenings := a.currentConservativeCallWidenings
	savedRegionFactTransforms := a.currentRegionFactTransforms
	savedSawPlainValueReturn := a.currentFuncSawPlainValueReturn

	a.currentScope = NewScope(a.globalScope)
	a.currentReturn = returnType
	a.currentFuncDecl = &ast.FuncDecl{Position: expr.Position, Name: "lambda", Params: append([]ast.ParamDecl(nil), expr.Params...), ReturnType: expr.ReturnType, Body: append([]ast.Stmt(nil), expr.Body...)}
	a.storeLivedCache = nil
	a.currentFuncType = fnType
	a.returnFreshShapeStatus = freshReturnTracker(returnType)
	a.currentRegions = map[*Symbol]regionState{}
	a.currentRegionsBorrowed = false
	a.currentRegionMarks = map[*Symbol]regionMarkState{}
	a.currentRegionRefs = map[*Symbol]regionRefState{}
	a.currentRegionRefsBorrowed = false
	a.currentAffineValues = map[affineValueKey]affineValueState{}
	a.currentBorrowedOwnerRefs = map[*Symbol]borrowedOwnerRefState{}
	a.currentFunctionValues = map[*Symbol]*FuncType{}
	a.currentSpecializedValueTypes = map[*Symbol]Type{}
	a.currentValueBindings = map[*Symbol]ast.Expr{}
	a.currentPackedVariantViews = map[*Symbol]*PackedVariantViewType{}
	a.currentPackedStores = map[string]*PackedEnumStoreType{}
	a.currentPackedStoreResolutions = map[*Symbol]packedStoreResolution{}
	a.currentFunctionUsedPermissions = map[string]bool{}
	a.currentFunctionUsedPermissionRefs = nil
	a.currentReturnProvenance = regionRefState{}
	a.currentReturnBorrowedOwnerRefs = borrowedOwnerRefSummary{}
	a.currentConservativeCallWidenings = map[*Symbol][]conservativeCallWidening{}
	a.currentRegionFactTransforms = nil
	a.currentFuncSawPlainValueReturn = false

	pendingBinding := a.pendingClosureBinding
	a.pendingClosureBinding = nil
	captureSyms := make([]*Symbol, 0, len(captures))
	for _, capture := range captures {
		sym := &Symbol{Name: capture.name, Kind: SymbolLocal, Type: capture.typ, Node: expr, Mutable: capture.mutable}
		a.defineLocal(sym, expr.Position)
		captureSyms = append(captureSyms, sym)
		a.recordValueBinding(sym, nil)
		if fnType, ok := capture.typ.(*FuncType); ok {
			a.currentFunctionValues[sym] = a.cloneFunctionValueType(fnType)
		}
		a.bindTrackedValueType(sym, capture.typ)
		a.bindActivePackedStoreType(capture.typ)
	}
	for i, param := range expr.Params {
		var paramType Type = invalidType
		if i < len(fnType.Params) {
			paramType = fnType.Params[i]
		}
		symType := paramType
		if ref, ok := paramType.(*RefType); ok && !ref.Mutable && a.paramIsMutable(param) {
			cloned := cloneRefType(ref)
			cloned.Mutable = true
			symType = cloned
		}
		sym := &Symbol{Name: param.Name, Kind: SymbolParam, Type: symType, Node: expr, ParamIndex: i, Mutable: a.paramIsMutable(param)}
		a.defineLocal(sym, param.Position)
		a.bindActivePackedStoreType(paramType)
		a.recordValueBinding(sym, nil)
		a.recordBorrowedOwnerRefParam(sym)
		if state, ok := a.abstractParamRegionRefStateForBinding(paramType, i); ok {
			a.recordResolvedRegionRefBinding(sym, state)
		}
	}

	if expr.BodyExpr != nil {
		expectedReturn := returnType
		if expectedReturn == nil || IsInvalidType(expectedReturn) {
			expectedReturn = nil
		}
		// Bare expr-lambda with no annotated/contextual error-union return (docs/64 Phase 5b): infer the
		// error return from the body. `try`-without-else / `raise` accumulate their propagated sets into
		// lambdaErrorAccum instead of checking a return type that isn't an error union yet.
		// Extended: also infer when the annotation is a plain value type (not an error union), so
		// `lambda() -> i64: raise IoErr.Bad` infers `-> i64 error[IoErr]` rather than erroring.
		savedAccumulate := a.lambdaErrorAccumulate
		savedAccum := a.lambdaErrorAccum
		_, annotatedReturnIsUnion := returnType.(*ErrorUnionType)
		inferErrorReturn := expr.ReturnType == nil || (!annotatedReturnIsUnion && !IsInvalidType(returnType) && returnType != nil)
		if _, ctxIsUnion := expectedReturn.(*ErrorUnionType); ctxIsUnion {
			inferErrorReturn = false // a concrete contextual error union already drives the check.
		}
		if inferErrorReturn {
			a.lambdaErrorAccumulate = true
			a.lambdaErrorAccum = nil
		}
		bodyType := a.analyzeValueExpr(expr.BodyExpr, expectedReturn)
		if inferErrorReturn && a.lambdaErrorAccum != nil && !a.lambdaErrorAccum.IsEmpty() {
			// The body propagated errors: the lambda returns `<value> error[accumulated]`. If the body
			// value is itself an error union (e.g. a tail call returning one), union into its set.
			if existing, ok := bodyType.(*ErrorUnionType); ok {
				bodyType = &ErrorUnionType{Value: existing.Value, Errors: UnionErrorSets(existing.Errors, a.lambdaErrorAccum)}
			} else {
				// A lambda whose body only ever raises (`lambda(n) => raise IoErr.Bad`)
				// yields a `<never>` value. Adopt the contextual value type so the
				// inferred callback type matches the combinator's `T error[R]` shape
				// (R then binds to the accumulated set); never→T is sound.
				valueType := bodyType
				if IsNeverType(valueType) {
					if expectedReturn != nil {
						valueType = expectedReturn
					} else if inferredErrorReturnValue != nil {
						valueType = inferredErrorReturnValue
					}
				}
				bodyType = &ErrorUnionType{Value: valueType, Errors: a.lambdaErrorAccum}
			}
		}
		a.lambdaErrorAccumulate = savedAccumulate
		a.lambdaErrorAccum = savedAccum
		// Adopt the inferred body type as the lambda return when there is no
		// annotated/contextual return to check against (returnType nil), OR when
		// error inference grew the body into an error union while the contextual
		// return was only a plain value type (`func(i64) -> i64` with a body that
		// `try`s/`raise`s): the inferred `i64 error[...]` must drive the return so
		// the propagated error set is preserved rather than rejected as a mismatch.
		_, ctxReturnIsUnion := returnType.(*ErrorUnionType)
		_, bodyIsUnion := bodyType.(*ErrorUnionType)
		adoptInferredErrorUnion := inferErrorReturn && bodyIsUnion && !ctxReturnIsUnion
		if returnType == nil || IsInvalidType(returnType) || adoptInferredErrorUnion {
			returnType = bodyType
			fnType.Return = bodyType
			a.currentReturn = bodyType
			a.returnFreshShapeStatus = freshReturnTracker(bodyType)
		}
		a.recordLambdaReturnExpr(expr.BodyExpr, bodyType)
		if !AssignableTo(a.matchReturnType(bodyType), bodyType) {
			a.errorf(expr.BodyExpr.Pos(), "return type expects %s, got %s", a.matchReturnType(bodyType), bodyType)
		}
	} else {
		// Block-lambda error inference (Phase 5b, block variant): mirror the bare
		// expr-lambda accumulation path. When the declared/contextual return is a
		// plain value type (not already an error union), enable lambdaErrorAccumulate
		// so that `raise` / `try`-without-else inside the body accumulate their error
		// sets instead of immediately erroring. After the body we upgrade fnType.Return
		// and a.currentReturn to the inferred error union.
		savedAccumulateBlock := a.lambdaErrorAccumulate
		savedAccumBlock := a.lambdaErrorAccum
		_, blockReturnIsUnion := fnType.Return.(*ErrorUnionType)
		blockInferError := !blockReturnIsUnion && !isVoidType(fnType.Return) && fnType.Return != nil && !IsInvalidType(fnType.Return)
		if blockInferError {
			a.lambdaErrorAccumulate = true
			a.lambdaErrorAccum = nil
		}
		for _, stmt := range expr.Body {
			a.analyzeStmt(stmt)
		}
		if blockInferError && a.lambdaErrorAccum != nil && !a.lambdaErrorAccum.IsEmpty() {
			// Upgrade the return type to an error union carrying the accumulated set.
			inferredReturn := &ErrorUnionType{Value: fnType.Return, Errors: a.lambdaErrorAccum}
			fnType.Return = inferredReturn
			a.currentReturn = inferredReturn
			returnType = inferredReturn
		}
		a.lambdaErrorAccumulate = savedAccumulateBlock
		a.lambdaErrorAccum = savedAccumBlock
		if !isVoidType(fnType.Return) && !blockDefinitelyExits(expr.Body) {
			a.errorf(expr.Pos(), "lambda body may reach the end without returning %s", fnType.Return)
		}
	}

	movedCaptures := a.lambdaMovedCaptures(captureSyms)
	if summary, ok := abstractParamOnlyRegionRefState(a.currentReturnProvenance); ok {
		fnType.ReturnProvenance = summary
	} else {
		fnType.ReturnProvenance = regionRefState{}
	}
	fnType.ReturnProvenanceKnown = true
	if hasBorrowedOwnerRefSummary(a.currentReturnBorrowedOwnerRefs) {
		fnType.ReturnBorrowedOwnerRefs = cloneBorrowedOwnerRefSummary(a.currentReturnBorrowedOwnerRefs)
	} else {
		fnType.ReturnBorrowedOwnerRefs = borrowedOwnerRefSummary{}
	}
	fnType.ReturnBorrowedOwnerRefsKnown = true
	fnType.FreshReturnShapeParams = inferredFreshReturnShapeParams(a.returnFreshShapeStatus)
	inferredRefs := canonicalizePermissionRefs(a.currentFunctionUsedPermissionRefs)
	inferredPermissions := permissionFamiliesFromRefs(inferredRefs)
	fnType.PermissionRefs = mergePermissionRefs(fnType.DeclaredPermissionRefs, inferredRefs)
	fnType.Permissions = mergePermissionFamilies(fnType.DeclaredPermissions, inferredPermissions)
	mutableCollector := permissionEffectCollector{analyzer: a, mutableGlobalsOnly: true, returnType: fnType.Return}
	mutableCollector.collectStmts(expr.Body)
	mutableCollector.collectExpr(expr.BodyExpr)
	fnType.MutableGlobalPermissionRefs = mutableCollector.refs()

	a.currentScope = savedScope
	a.currentReturn = savedReturn
	a.currentFuncDecl = savedFuncDecl
	a.storeLivedCache = nil
	a.currentFuncType = savedFuncType
	a.returnFreshShapeStatus = savedReturnFreshStatus
	a.currentRegions = savedRegions
	a.currentRegionsBorrowed = savedRegionsBorrowed
	a.currentRegionMarks = savedRegionMarks
	a.currentRegionRefs = savedRegionRefs
	a.currentRegionRefsBorrowed = savedRegionRefsBorrowed
	a.checkLambdaCapturesStillValid(expr)
	a.currentAffineValues = savedAffineValues
	a.currentBorrowedOwnerRefs = savedBorrowedOwnerRefs
	a.currentFunctionValues = savedFunctionValues
	a.currentSpecializedValueTypes = savedSpecializedValueTypes
	a.currentValueBindings = savedValueBindings
	a.currentPackedVariantViews = savedPackedVariantViews
	a.currentPackedStores = savedPackedStores
	a.currentPackedStoreResolutions = savedPackedStoreResolutions
	a.currentFunctionUsedPermissions = savedFunctionPermissions
	a.currentFunctionUsedPermissionRefs = savedFunctionPermissionRefs
	a.currentReturnProvenance = savedReturnProvenance
	a.currentReturnBorrowedOwnerRefs = savedReturnBorrowedOwnerRefs
	a.currentConservativeCallWidenings = savedConservativeCallWidenings
	a.currentRegionFactTransforms = savedRegionFactTransforms
	a.currentFuncSawPlainValueReturn = savedSawPlainValueReturn

	a.pendingClosureBinding = pendingBinding
	a.consumeOneShotClosureCaptures(expr, movedCaptures)
	a.pendingClosureBinding = nil
	a.recordAnalyzedExprType(expr, fnType)
	return fnType
}

func captureNames(captures []lambdaCaptureBinding) []string {
	names := make([]string, 0, len(captures))
	for _, capture := range captures {
		names = append(names, capture.name)
	}
	return names
}

func (a *Analyzer) collectLambdaCaptures(expr *ast.LambdaExpr) []lambdaCaptureBinding {
	if a == nil || expr == nil || a.currentScope == nil {
		return nil
	}
	collector := newDeferCaptureCollector(a, a.currentScope)
	for _, param := range expr.Params {
		if param.Name != "" {
			collector.rootLocals[param.Name] = true
		}
	}
	if expr.BodyExpr != nil {
		collector.collectExpr(expr.BodyExpr, cloneParallelForLocals(collector.rootLocals))
	} else {
		collector.collectStmts(expr.Body)
	}
	bindings := make([]lambdaCaptureBinding, 0, len(collector.captureOrder))
	for _, name := range collector.captureOrder {
		sym, ok := a.currentScope.Lookup(name)
		if !ok || sym == nil {
			continue
		}
		switch sym.Kind {
		case SymbolLocal, SymbolParam:
		default:
			if sym.Kind == SymbolRegion || sym.Kind == SymbolRegionMark {
				a.errorf(expr.Pos(), "lambda cannot capture %q", name)
			}
			continue
		}
		captureType := a.currentTrackedValueType(sym)
		if captureType == nil {
			captureType = sym.Type
		}
		if fnType, ok := a.lookupCurrentFunctionValueType(sym); ok {
			captureType = fnType
		}
		// The capture reads as its source does (a capture symbol never promotes on its own).
		captureType = promoteWritableRefType(captureType, symbolPromotesWritableRef(sym))
		bindings = append(bindings, lambdaCaptureBinding{name: name, typ: captureType, mutable: sym.Mutable})
	}
	return bindings
}

// errorUnionReturnHint tailors the "requires an error-union return" diagnostic
// for `try`/`raise`. Bare lambdas infer propagated error sets when they have an
// expected function type; if a lambda still reaches this diagnostic, point at the
// explicit fallback spelling. Empty outside a lambda, where the function header
// is the obvious place to add the union.
func (a *Analyzer) errorUnionReturnHint() string {
	if a != nil && a.currentFuncDecl != nil && a.currentFuncDecl.Name == "lambda" {
		return "; annotate the lambda return type (e.g. `lambda() -> T error[E] => ...`) or move the body into a named function"
	}
	return ""
}

func (a *Analyzer) recordLambdaReturnExpr(value ast.Expr, valueType Type) {
	if value == nil || a.currentReturn == nil {
		return
	}
	if refState, ok := a.regionRefStateForExpr(value); ok {
		if region, _, ok := firstLiveRegionDependency(refState); ok && region != nil {
			if _, isRef := valueType.(*RefType); isRef {
				a.errorf(value.Pos(), localRegionEscapeMessage("reference", region.Name))
			} else {
				a.errorf(value.Pos(), localRegionEscapeMessage("value", region.Name))
			}
		}
		if hasRegionProvenance(refState) {
			if merged, ok := mergeRegionRefStates(a.currentReturnProvenance, refState); ok {
				a.currentReturnProvenance = merged
			} else if !hasRegionProvenance(a.currentReturnProvenance) {
				a.currentReturnProvenance = cloneRegionRefState(refState)
			}
		}
	}
	if ownerState, ok := a.borrowedOwnerRefStateForExpr(value); ok {
		if summary, ok := abstractParamOnlyBorrowedOwnerRefSummary(ownerState); ok {
			if merged, ok := mergeBorrowedOwnerRefSummary(a.currentReturnBorrowedOwnerRefs, summary); ok {
				a.currentReturnBorrowedOwnerRefs = merged
			} else if !hasBorrowedOwnerRefSummary(a.currentReturnBorrowedOwnerRefs) {
				a.currentReturnBorrowedOwnerRefs = summary
			}
		}
	}
	a.recordFreshReturnBindings(valueType)
	a.consumeAffineValueExpr(value, a.matchReturnType(valueType), "return")
}
