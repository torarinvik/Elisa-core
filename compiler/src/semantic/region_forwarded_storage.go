package semantic

import (
	"fmt"
	"slices"

	"elisacore/src/ast"
	"elisacore/src/regionframesyntax"
)

// This file follows storage that one call builds and another call is handed: into what the
// second returns, or into a container it keeps its argument in.

// builtValueMayOwnStorage reports whether value, or the value it is a field of, may own
// storage such as an array's. A handle of a packed enum does not: what it names lives in a
// store. Nor does a view taken of a local: returning one is refused, through a call or not.
// A value whose type is not known yet may.
func (a *Analyzer) builtValueMayOwnStorage(value ast.Expr) bool {
	value = unwrapParenForRegionPoly(value)
	for {
		field, ok := value.(*ast.FieldExpr)
		if !ok {
			break
		}
		value = unwrapParenForRegionPoly(field.Object)
	}
	call, ok := value.(*ast.CallExpr)
	if !ok {
		return true
	}
	if method, ok := unwrapParenForRegionPoly(call.Func).(*ast.FieldExpr); ok && viewReturningMethods[method.Field] {
		return false
	}
	callee := a.regionPolyCalleeFuncType(call)
	if callee == nil {
		return true
	}
	// A builder can return the region of its input. In add([], x).add(y)
	// the inner call's result has a region parameter, but its backing still
	// belongs to the surrounding function. Follow the input to its origin.
	switch callee.Return.(type) {
	case *DArrayType, *DictType, *SetType:
		return true
	}
	return argCarriesRegionlessBacking(callee.Return)
}

// structLiteralDefaultsOwnStorage reports whether literal leaves to its default a field of
// its struct that can own storage, such as an array that starts empty.
func (a *Analyzer) structLiteralDefaultsOwnStorage(literal *ast.StructLitExpr) bool {
	if a == nil || literal == nil || literal.CopyBase != nil || len(literal.Spreads) != 0 {
		return false
	}
	named, _, visible := a.lookupVisibleType(literal.Name)
	if !visible {
		return false
	}
	structType, ok := StripAggregateStateType(named).(*StructType)
	if !ok || structType == nil || structType.Decl == nil {
		return false
	}
	written := make(map[string]bool, len(literal.Args))
	for index := range literal.Args {
		if index < len(literal.ArgNames) && literal.ArgNames[index] != "" {
			written[literal.ArgNames[index]] = true
		} else if index < len(structType.Decl.Fields) {
			written[structType.Decl.Fields[index].Name] = true
		}
	}
	for _, declared := range structType.Decl.Fields {
		field, found := structType.Fields[declared.Name]
		if found && !written[declared.Name] && a.typeMayOwnArenaStorage(field.Type, map[string]bool{}) {
			return true
		}
	}
	return false
}

// keptParameters answers which parameters a function stores in which of its container
// parameters, for one run of the region parameter inference. Bodies do not change during it.
type keptParameters struct {
	funcByName map[string]*ast.FuncDecl
	calls      map[*ast.FuncDecl][]knownCall
	answers    map[keptParameter]bool
}

// keptParameter asks whether fn stores its parameter at index kept in the one at index target.
type keptParameter struct {
	fn           *ast.FuncDecl
	target, kept int
}

// knownCall is a call of a declared function, with its arguments in parameter order.
type knownCall struct {
	callee *ast.FuncDecl
	args   []ast.Expr
}

func newKeptParameters(funcByName map[string]*ast.FuncDecl) *keptParameters {
	return &keptParameters{funcByName: funcByName, calls: map[*ast.FuncDecl][]knownCall{}, answers: map[keptParameter]bool{}}
}

// containerParamForwardedWithRegionValue reports whether the body passes the named container
// parameter to a function that stores another argument in it, where that argument is built by
// this body: `told(kept, made())` with `def told(kept, sent): kept.push(sent)`. The argument
// must then be built in the parameter's region, just as for `kept.push(made())`.
func (a *Analyzer) containerParamForwardedWithRegionValue(fn *ast.FuncDecl, name string, stores *keptParameters, funcScopes map[*ast.FuncDecl]scopedDecl) bool {
	var regionValued func(ast.Expr) bool
	return stores.anyForwardedWith(fn, name, func(asked keptParameter, value ast.Expr) bool {
		if regionValued == nil {
			regionValued = a.regionValueTester(fn, stores.funcByName, funcScopes)
		}
		return regionValued(value) && stores.keeps(asked)
	})
}

// callsIn lists the calls of declared functions in fn, reading its body only once.
func (k *keptParameters) callsIn(fn *ast.FuncDecl) []knownCall {
	calls, known := k.calls[fn]
	if known {
		return calls
	}
	walkPruned(fn.Body, func(node any) bool {
		if expr, ok := node.(ast.Expr); ok {
			name, _, isCall := ast.PrepassCallShape(expr)
			if callee := k.funcByName[name]; isCall && callee != nil {
				_, args, _ := ast.PrepassCallArgsByParam(expr, callee.Params)
				calls = append(calls, knownCall{callee: callee, args: args})
			}
		}
		return true
	})
	k.calls[fn] = calls
	return calls
}

// anyForwardedWith asks accept about every argument that fn passes along with the named
// container to a declared function, and the parameters that the two bind there. A scalar
// holds no storage, so accept is not asked about one.
func (k *keptParameters) anyForwardedWith(fn *ast.FuncDecl, name string, accept func(asked keptParameter, value ast.Expr) bool) bool {
	for _, call := range k.callsIn(fn) {
		params := call.callee.Params
		for target, container := range call.args {
			if target >= len(params) || container == nil || !forwardsParamIdent(container, name) {
				continue
			}
			for kept, value := range call.args {
				if kept == target || kept >= len(params) || value == nil || storeFlowScalarTypeExpr(params[kept].Type) {
					continue
				}
				if accept(keptParameter{fn: call.callee, target: target, kept: kept}, value) {
					return true
				}
			}
		}
	}
	return false
}

// keeps reports whether a function grows its container parameter with something that mentions
// another of its parameters, itself or through a function it calls. A store it does not see
// is refused where the call is checked.
func (k *keptParameters) keeps(asked keptParameter) bool {
	if answer, known := k.answers[asked]; known {
		return answer
	}
	visited := map[keptParameter]bool{}
	answer := k.search(asked, visited)
	if !answer {
		// The search then followed everything these reach, and none of it stores.
		for each := range visited {
			k.answers[each] = false
		}
	}
	k.answers[asked] = answer
	return answer
}

func (k *keptParameters) search(asked keptParameter, visited map[keptParameter]bool) bool {
	if answer, known := k.answers[asked]; known {
		return answer
	}
	if visited[asked] {
		return false
	}
	visited[asked] = true
	fn := asked.fn
	target := &fn.Params[asked.target]
	mentions := mentionsOfParam(fn, asked.kept)
	return regionframesyntax.ContainerGrowthHasArgument(fn.Body, target, containerGrowthMethods, mentions) ||
		k.anyForwardedWith(fn, target.Name, func(next keptParameter, value ast.Expr) bool {
			return mentions(value) && k.search(next, visited)
		})
}

// mentionsOfParam tells whether a value mentions fn's parameter at index, or a local made from it.
func mentionsOfParam(fn *ast.FuncDecl, index int) func(ast.Expr) bool {
	carriers := map[string]bool{fn.Params[index].Name: true}
	walkStoreScanNodes(fn.Body, func(node any) {
		if local, ok := node.(*ast.VarDeclStmt); ok && local != nil && local.Value != nil && storeScanMentions(local.Value, carriers) {
			carriers[local.Name] = true
		}
	})
	return func(value ast.Expr) bool { return storeScanMentions(value, carriers) }
}

// bodyFacts names what fn's body alone adds to the answers of keeps: which parameters it stores
// in which, and which pairs of them it passes on together. Bodies with equal facts give every
// caller equal answers, whatever the functions they pass their parameters on to do.
func (k *keptParameters) bodyFacts(fn *ast.FuncDecl) []string {
	var facts []string
	for target := range fn.Params {
		container := &fn.Params[target]
		passedOn := k.anyForwardedWith(fn, container.Name, func(keptParameter, ast.Expr) bool { return true })
		if !passedOn && !paramContainerIsGrown(fn.Body, container) {
			continue
		}
		for kept := range fn.Params {
			if kept == target || storeFlowScalarTypeExpr(fn.Params[kept].Type) {
				continue
			}
			mentions := mentionsOfParam(fn, kept)
			if regionframesyntax.ContainerGrowthHasArgument(fn.Body, container, containerGrowthMethods, mentions) {
				facts = append(facts, fmt.Sprintf("%d<%d", target, kept))
			}
			k.anyForwardedWith(fn, container.Name, func(next keptParameter, value ast.Expr) bool {
				if mentions(value) {
					facts = append(facts, fmt.Sprintf("%d<%d:%s", target, kept, next.text()))
				}
				return false
			})
		}
	}
	slices.Sort(facts)
	return facts
}

// text names the question by the callee's declaration, which stays the same across processes.
func (asked keptParameter) text() string {
	return fmt.Sprintf("%s|%s@%d<%d", retainedLineKey(asked.fn.Pos()), asked.fn.Name, asked.target, asked.kept)
}

// builtValuesPassedOn names the calls that pass the named container parameter on together with
// a value that fn builds.
func (a *Analyzer) builtValuesPassedOn(fn *ast.FuncDecl, name string, stores *keptParameters, funcScopes map[*ast.FuncDecl]scopedDecl) []string {
	var calls []string
	regionValued := a.regionValueTester(fn, stores.funcByName, funcScopes)
	stores.anyForwardedWith(fn, name, func(asked keptParameter, value ast.Expr) bool {
		if regionValued(value) {
			calls = append(calls, asked.text())
		}
		return false
	})
	slices.Sort(calls)
	return calls
}

// checkKeptOwnedArguments refuses a call that may store an argument's own storage, such as
// an array, in a container that outlives that storage. Its element type names no region, so
// checkCallArgumentRegionStoreEscape has nothing to compare there.
func (a *Analyzer) checkKeptOwnedArguments(call *ast.CallExpr, args []ast.Expr, index int) bool {
	containerType := stripRefForBounds(a.exprType(args[index]))
	targetRegion := a.containerRegionOf(containerType)
	if targetRegion == "" || !storedValuesCarryRegionlessBacking(containerType, storeElements) {
		return false
	}
	var callee *ast.FuncDecl
	if decl, ok := a.resolveReadOnlyScanCallee(call); ok && decl != nil && storeFlowCallFitsParams(decl, call) && !funcHasArenaParam(decl) {
		callee = decl
	}
	for other, arg := range args {
		if other == index || arg == nil || !a.holds(stripRefForBounds(a.exprType(arg)), heldStorage) || a.callArgNeverReaches(call, other, index) {
			continue
		}
		mode := storeHeader
		if callee != nil {
			mode = a.calleeStoreModeInto(callee, other, index)
		}
		if mode == storeNone || mode == storeViews || mode == storeElements && !a.elementsOwnStorage(a.exprType(arg)) {
			continue
		}
		for _, region := range append(a.storeCallArgRegions(arg, mode), a.builtStorageRegions(arg)...) {
			if a.isCompilerGeneratedAutoRegion(region) && a.autoRegionAdoptsCallerArena(targetRegion) || !a.regionStoreEscapes(targetRegion, region) {
				continue
			}
			a.reportCallStoreEscape(arg, region, targetRegion, index)
			return true
		}
	}
	return false
}

// elementsOwnStorage reports whether what is read out of a value of type t owns storage.
func (a *Analyzer) elementsOwnStorage(t Type) bool {
	t = stripRefForBounds(t)
	if elem, ok := darrayElemType(t); ok {
		t = elem
	}
	return a.holds(t, heldStorage)
}

// builtStorageRegions lists the regions that evaluating value, an argument of a call, builds
// storage of its own in.
func (a *Analyzer) builtStorageRegions(value ast.Expr) []string {
	value = unwrapParenForRegionPoly(value)
	var regions []string
	switch n := value.(type) {
	case *ast.StructLitExpr:
		for _, field := range n.Args {
			if field != nil && a.holds(a.exprType(field), heldStorage) {
				regions = append(regions, a.builtStorageRegions(field)...)
			}
		}
		return regions
	case *ast.ListLitExpr, *ast.ListComprehensionExpr:
		return append(regions, a.activeContainerRegionName())
	case *ast.CallExpr:
		if a.isCompilerBuiltinHelperCall(n, "clone") {
			return append(regions, a.activeContainerRegionName())
		}
	}
	if a.exprIsRegionPolyResultCarryingRegionData(value, a.exprType(value)) {
		if region, ok := a.regionPolymorphicCallerRegionArg(); ok {
			regions = append(regions, region.(*ast.Ident).Name)
		}
	}
	return regions
}

func (a *Analyzer) reportCallStoreEscape(arg ast.Expr, region, targetRegion string, index int) {
	value, target := a.regionDisplayName(region), a.regionDisplayName(targetRegion)
	a.errorf(arg.Pos(), "call may store a value in region %q into longer-lived region %q through argument %d; region %q is freed first, leaving a dangling reference. Copy it into region %q (or a region that outlives %q) before the call", value, target, index+1, value, target, target)
}
