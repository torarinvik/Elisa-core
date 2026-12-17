package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/regionframesyntax"
)

// A typed reference local takes the region of what it is declared from, and its containers
// grow there (concreteContainerRegionBindingType). `r <- other` may make it stand for a
// container of another region, and after a conditional or in a loop which of the two it stands
// for is only known at run time. Such a local is given no region, so growth through it is
// refused wherever it happens.

// mayBeRepointed reports whether the function assigns the reference local DECL declares
// something that may lie in another region than its initializer: a place rooted at another
// name. `r <- &r.next` and, after `r: T& = &rows[0]`, `r <- &rows[1]` stay in the region.
func (a *Analyzer) mayBeRepointed(decl *ast.VarDeclStmt) bool {
	if !a.returnBorrowLocalRebound(decl.Name) {
		return false
	}
	if a.currentFuncDecl == nil {
		return true
	}
	root, repointed := referentRootName(decl.Value), false
	noteAssignment := func(target, value ast.Expr) {
		if ident, ok := stripOptimizationParens(target).(*ast.Ident); ok && ident != nil && ident.Name == decl.Name {
			other := referentRootName(value)
			repointed = repointed || other == "" || (other != decl.Name && other != root)
		}
	}
	walkPruned(a.currentFuncDecl.Body, func(node any) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			if n != nil {
				noteAssignment(n.Target, n.Value)
			}
		case *ast.AsRefAssignStmt:
			if n != nil {
				noteAssignment(n.Target, n.Value)
			}
		case *ast.TupleBindStmt:
			if n != nil && !n.Declare {
				for _, target := range n.Names {
					repointed = repointed || target.Name == decl.Name
				}
			}
		}
		return !repointed
	})
	return repointed
}

// referentRootName is the name that the place VALUE refers to is rooted at, or "".
func referentRootName(value ast.Expr) string {
	for {
		switch n := regionframesyntax.UnwrapRegionValue(value).(type) {
		case *ast.Ident:
			return n.Name
		case *ast.FieldExpr:
			value = n.Object
		case *ast.IndexExpr:
			value = n.Object
		case *ast.GetExpr:
			value = n.Value
		case *ast.AddrOfExpr:
			value = n.Operand
		default:
			return ""
		}
	}
}
