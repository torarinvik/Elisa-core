package semantic

import (
	"slices"

	"elisacore/src/ast"
)

// Analysing a body rewrites `receiver.function(arguments)` into `function(receiver, arguments)`
// and puts labelled arguments in parameter order. A view was copied before that, so its calls get
// the same two rewrites here, resolved by the same lookups from declared types alone. A call that
// is not certain keeps its source form, which a scan reads as an unknown callee.

// resolveCallsOfView resolves the calls in view, the view of member.
func (a *Analyzer) resolveCallsOfView(member *ast.FuncDecl, view *storeScanCycleView) {
	if !a.rewriteCallsOfView(view.decl) {
		return
	}
	// Resolving a receiver memoizes types and indexes of the syntax before the rewrite. A copy
	// starts without them.
	if resolved := a.copyForView(member, view.decl); resolved != nil {
		view.decl = resolved
	}
}

// rewriteCallsOfView reports whether it rewrote a call of view.
func (a *Analyzer) rewriteCallsOfView(view *ast.FuncDecl) bool {
	defer a.enterDeclarationNamespace(view)()
	local := a.storeFlowBinderIndexFor(view).binderNames()
	visited := map[*ast.CallExpr]bool{}
	rewritten := false
	var visit func(call *ast.CallExpr)
	visit = func(call *ast.CallExpr) {
		if visited[call] {
			return
		}
		visited[call] = true
		if field, isField := call.Func.(*ast.FieldExpr); isField && field != nil {
			// The receiver's type may be the result of another such call.
			if receiver, isCall := storeScanUnwrap(field.Object).(*ast.CallExpr); isCall && receiver != nil {
				visit(receiver)
			}
			if a.rewriteReceiverCallOfView(view, call, field) {
				rewritten = true
			}
		}
		if name, isName := call.Func.(*ast.Ident); isName && !local[name.Name] && a.orderLabelledCall(call) {
			rewritten = true
		}
	}
	walkStoreScanNodes(view.Body, func(node any) {
		if call, isCall := node.(*ast.CallExpr); isCall && call != nil {
			visit(call)
		}
	})
	return rewritten
}

// rewriteReceiverCallOfView rewrites a call on a struct value as rewriteExtensionMethodCall does.
// Builtin types are left out: their methods need no function declaration.
func (a *Analyzer) rewriteReceiverCallOfView(view *ast.FuncDecl, call *ast.CallExpr, field *ast.FieldExpr) bool {
	if field.Object == nil || field.Field == "drop" || proofCarryingViewReceiverHelper(field.Field) ||
		a.interfaceMethodRefs[field] != nil || a.exprResolvesToTypePath(field.Object) {
		return false
	}
	receiver, known := a.storeScanExprType(view, field.Object)
	if !known || receiver == nil {
		if receiver, known = a.storeScanParamProjectionType(view, field.Object); !known || receiver == nil {
			return false
		}
	}
	structure, isStruct := StripAggregateStateType(unwrapReceiverRef(receiver)).(*StructType)
	if !isStruct || structure == nil || structure.Dynamic != nil {
		return false
	}
	if _, isMember := a.lookupFieldNoError(receiver, field.Field); isMember {
		return false
	}
	if method, found, err := a.lookupVisibleExtensionMethod(field.Field, receiver); found || method != nil || err != nil {
		return false
	}
	symbol, found, err := a.lookupVisibleUFCSFunctionWithArity(field.Field, receiver, 1+len(call.Args))
	if !found || symbol == nil || err != nil {
		return false
	}
	function, _ := symbol.Type.(*FuncType)
	if function == nil || len(function.Params) == 0 {
		return false
	}
	prependCallReceiver(call, a.prepareUFCSReceiverArg(field.Object, receiver, function.Params[0]))
	call.Func = &ast.Ident{Position: field.Position, Name: symbol.Name}
	return true
}

// orderLabelledCall gives call the arguments its callee receives, in parameter order and with
// omitted defaults filled in, as resolveFunctionCallArgs does.
func (a *Analyzer) orderLabelledCall(call *ast.CallExpr) bool {
	if call.ResolvedArgsValid || call.HasArgForward || call.NamedArgCount() == 0 {
		return false
	}
	callee, resolved := a.resolveReadOnlyScanCallee(call)
	if !resolved || callee == nil {
		return false
	}
	symbol := a.funcDeclSymbols[callee]
	if symbol == nil {
		return false
	}
	function, _ := symbol.Type.(*FuncType)
	if function == nil || function.Variadic {
		return false
	}
	ordered := a.orderLabelledArguments(call, function)
	if ordered == nil {
		return false
	}
	call.ResolvedArgs, call.ResolvedArgsValid = ordered, true
	return true
}

// orderLabelledArguments is nil when the labels do not name each parameter at most once or leave
// out one without a default: the analysis of the body reports such a call.
func (a *Analyzer) orderLabelledArguments(call *ast.CallExpr, function *FuncType) []ast.Expr {
	count := funcTypeExplicitParamCount(function)
	if len(function.ExplicitParamNames) != count {
		return nil
	}
	ordered := make([]ast.Expr, count)
	positional := 0
	for _, item := range orderedCallArgItems(call) {
		argument, position := call.Args[item.ArgIndex], positional
		if label := call.ArgName(item.ArgIndex); label == "" {
			positional++
		} else {
			position = slices.Index(function.ExplicitParamNames, label)
			if call.ArgIsShorthand(item.ArgIndex) {
				argument = &ast.Ident{Position: argument.Pos(), Name: label}
			}
		}
		if position < 0 || position >= count || ordered[position] != nil {
			return nil
		}
		ordered[position] = argument
	}
	for position := range ordered {
		if ordered[position] != nil {
			continue
		}
		if !funcTypeExplicitParamHasDefault(function, position) {
			return nil
		}
		if ordered[position] = a.copyDefaultArg(function, position); ordered[position] == nil {
			return nil
		}
	}
	return ordered
}
