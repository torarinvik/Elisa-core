package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A bare try falls through only on success. By-value immutable view headers
// retain their lengths even if the callee writes through another alias.
// Never import a fact about a recovered error, result, or mutable binding.
func (a *Analyzer) recordTryViewPostconditions(expr ast.Expr) {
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
	subst := map[string]ast.Expr{}
	for i, param := range decl.Params {
		id, ok := args[i].(*ast.Ident)
		formal, typed := param.Type.(*ast.BuiltinTypeExpr)
		if !ok || !typed || formal.Name != "view" || a.paramIsMutable(param) {
			continue
		}
		sym, found := a.currentScope.Lookup(id.Name)
		if !found || sym == nil || sym.Kind != SymbolParam || sym.Node != a.currentFuncDecl || symbolRootMutable(sym) {
			continue
		}
		if _, view := sym.Type.(*ViewType); view {
			subst[param.Name] = id
		}
	}
	length := func(e ast.Expr) bool {
		field, ok := stripOptimizationParens(e).(*ast.FieldExpr)
		if !ok || field.Safe || field.Field != "len" {
			return false
		}
		id, ok := field.Object.(*ast.Ident)
		return ok && subst[id.Name] != nil
	}
	for _, ensure := range decl.EnsureValues {
		for _, part := range splitConjuncts(ensure) {
			eq, ok := stripOptimizationParens(part).(*ast.BinaryExpr)
			if !ok || eq.Op != lexer.TOKEN_EQEQ || eq.LoweredCall != nil || !length(eq.Left) || !length(eq.Right) {
				continue
			}
			if fact, ok := a.substituteTypedIdents(eq, subst, 0); ok {
				a.addProofReportOrigin(decl)
				a.recordSMTAssertFact(fact)
			}
		}
	}
}
