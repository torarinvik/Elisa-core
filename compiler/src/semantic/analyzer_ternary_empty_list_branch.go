package semantic

import "elisacore/src/ast"

// analyzeTernaryBranches analyzes the two branches of a conditional that has no
// expected type, each in the scope its condition refines. An empty list literal `[]`
// has no type of its own: when one branch is one and the other is not, the other
// branch is analyzed first and its type is what the empty literal builds, so
// `program if accepted else []` is typed like `program`. Each branch starts from the
// same entry state, so the order changes nothing else.
func (a *Analyzer) analyzeTernaryBranches(n *ast.TernaryExpr) (Type, affineFlowSnapshot, Type, affineFlowSnapshot) {
	valueEmpty, altEmpty := isEmptyListLiteral(n.Value), isEmptyListLiteral(n.Alt)
	switch {
	case altEmpty && !valueEmpty:
		left, leftSnapshot := a.analyzeExprInConditionAffineScope(n.Value, a.currentScope, n.Cond, true)
		right, rightSnapshot := a.analyzeValueExprInConditionAffineScope(n.Alt, left, a.currentScope, n.Cond, false)
		return left, leftSnapshot, right, rightSnapshot
	case valueEmpty && !altEmpty:
		right, rightSnapshot := a.analyzeExprInConditionAffineScope(n.Alt, a.currentScope, n.Cond, false)
		left, leftSnapshot := a.analyzeValueExprInConditionAffineScope(n.Value, right, a.currentScope, n.Cond, true)
		return left, leftSnapshot, right, rightSnapshot
	}
	left, leftSnapshot := a.analyzeExprInConditionAffineScope(n.Value, a.currentScope, n.Cond, true)
	right, rightSnapshot := a.analyzeExprInConditionAffineScope(n.Alt, a.currentScope, n.Cond, false)
	return left, leftSnapshot, right, rightSnapshot
}

// isEmptyListLiteral reports whether expr is `[]`, possibly in parentheses.
func isEmptyListLiteral(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return n != nil && isEmptyListLiteral(n.Inner)
	case *ast.ListLitExpr:
		return n != nil && !n.Brace && n.Owner == nil && len(n.Elems) == 0
	}
	return false
}
