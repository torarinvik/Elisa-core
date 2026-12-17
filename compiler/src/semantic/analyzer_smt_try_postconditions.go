package semantic

import "elisacore/src/ast"

// A bare try falls through only on success. By-value immutable view headers
// retain their lengths even if the callee writes through another alias.
// Never import a fact about a recovered error, result, or mutable binding.
func (a *Analyzer) recordTryPostconditions(expr ast.Expr) {
	propagated, ok := expr.(*ast.TryExpr)
	if !ok || !a.smtEnabled || propagated.Fallback != nil || propagated.Recovery != nil || a.currentFuncDecl == nil {
		return
	}
	call, ok := propagated.Value.(*ast.CallExpr)
	if !ok || call.ResolvedCommonArgs != nil {
		return
	}
	decl, ok := a.resolveDirectCallFuncDeclForReport(call)
	if !ok || decl == nil || len(decl.EnsureValues) == 0 || len(decl.Requires) != 0 || len(decl.TypeParams) != 0 {
		return
	}
	args := proofCallArgs(call)
	if len(args) != len(decl.Params) {
		return
	}
	signature, ok := a.exprType(call.Func).(*FuncType)
	if !ok || len(signature.Params) != len(args) {
		return
	}
	subst := map[string]ast.Expr{}
	for i, param := range decl.Params {
		id, ok := args[i].(*ast.Ident)
		if !ok || a.paramIsMutable(param) {
			continue
		}
		sym, found := a.currentScope.Lookup(id.Name)
		if !found || sym == nil || sym.Kind != SymbolParam || sym.Node != a.currentFuncDecl || symbolRootMutable(sym) {
			continue
		}
		// A conversion can change the value seen by the callee.
		if !SameType(sym.Type, signature.Params[i]) {
			continue
		}
		_, view := sym.Type.(*ViewType)
		if view || IsIntegralType(sym.Type) {
			subst[param.Name] = id
		}
	}
	operand := func(e ast.Expr) bool {
		switch n := stripOptimizationParens(e).(type) {
		case *ast.IntLit:
			return true
		case *ast.Ident:
			return subst[n.Name] != nil && IsIntegralType(a.exprType(subst[n.Name]))
		case *ast.FieldExpr:
			id, ok := n.Object.(*ast.Ident)
			if !ok || n.Safe || n.Field != "len" || subst[id.Name] == nil {
				return false
			}
			_, view := a.exprType(subst[id.Name]).(*ViewType)
			return view
		}
		return false
	}
	for _, ensure := range decl.EnsureValues {
		for _, part := range splitConjuncts(ensure) {
			comparison, ok := stripOptimizationParens(part).(*ast.BinaryExpr)
			if !ok || !isNumericComparisonOperator(comparison.Op) || comparison.LoweredCall != nil || !operand(comparison.Left) || !operand(comparison.Right) {
				continue
			}
			if fact, ok := a.substituteTypedIdents(comparison, subst, 0); ok {
				a.addProofReportOrigin(decl)
				a.recordSMTAssertFact(fact)
			}
		}
	}
}
