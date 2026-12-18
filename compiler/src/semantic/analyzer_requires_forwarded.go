package semantic

import "elisacore/src/ast"

func (a *Analyzer) forwardsIntegerParameter(formal ast.GenericParam, name string) bool {
	if a.currentFuncDecl == nil || !isIntegerBuiltinName(formal.InterfaceBound) {
		return false
	}
	for _, actual := range a.currentFuncDecl.GenericParams {
		if actual.Name == name {
			return actual.Kind == ast.GenericParamValue && actual.InterfaceBound == formal.InterfaceBound
		}
	}
	return false
}

// Match only identical integer expressions over immutable value parameters and
// constants in the same namespace. No arithmetic simplification is valid here
// without accounting for the operands' machine widths and wrapping behavior.
func (a *Analyzer) forwardedRequirement(goal ast.Expr, names map[string]string, subst map[string]ast.Expr) bool {
	if a.inClosedWorldProof || a.ghostReadAllowed != 0 || a.currentFuncDecl == nil {
		return false
	}
	for _, req := range a.currentFuncDecl.Requires {
		if a.sameForwardedTerm(goal, req, names, subst) {
			return true
		}
	}
	return false
}

func (a *Analyzer) sameForwardedTerm(goal, fact ast.Expr, names map[string]string, subst map[string]ast.Expr) bool {
	switch left := stripOptimizationParens(goal).(type) {
	case *ast.BinaryExpr:
		right, ok := stripOptimizationParens(fact).(*ast.BinaryExpr)
		return ok && left.Op == right.Op && a.sameForwardedTerm(left.Left, right.Left, names, subst) && a.sameForwardedTerm(left.Right, right.Right, names, subst)
	case *ast.IntLit:
		right, ok := stripOptimizationParens(fact).(*ast.IntLit)
		return ok && left.Value == right.Value && left.Suffix == right.Suffix && left.IsHex == right.IsHex
	case *ast.Ident:
		right, ok := stripOptimizationParens(fact).(*ast.Ident)
		if !ok || subst[left.Name] != nil {
			return false
		}
		if actual, ok := names[left.Name]; ok {
			return actual == right.Name
		}
		if left.Name != right.Name {
			return false
		}
		if _, local := a.lookupLocalSymbol(right.Name); local {
			return false
		}
		if _, param := a.lookupConstParam(right.Name); param {
			return false
		}
		key := left.Name
		if a.currentNamespace != "" {
			key = a.currentNamespace + "." + key
		}
		value, found := a.constValues[key]
		return found && value.Kind == ConstInt
	}
	return false
}
