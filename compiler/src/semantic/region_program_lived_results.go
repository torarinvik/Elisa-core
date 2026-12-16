package semantic

import "elisacore/src/ast"

// resultDeclaredProgramLived reports that fnType's declared result names a program region for
// all the storage it holds (`-> sview @source`). Its return check admits only program-lived bytes
// (checkProgramRegionSlotStore), so the function allocates nothing for its caller, whatever
// locals it hands to the call that computes the result. `-> (bool, darray[sview @source])` is
// not such a result: the array itself is the caller's.
func (a *Analyzer) resultDeclaredProgramLived(fnType *FuncType) bool {
	if len(a.programRegions) == 0 || fnType == nil || fnType.Return == nil {
		return false
	}
	result := fnType.Return
	if fallible, ok := result.(*ErrorUnionType); ok && fallible != nil {
		result = fallible.Value
	}
	return a.isProgramRegion(containerOrEntryRegion(result)) && a.typeIsProgramLivedCached(result)
}

// mergeBranchValueTypes merges the types of two branches that yield one value. Types that differ
// only in region are the same type, and the value lives in a program region only when both
// branches do: the result keeps the branch type that does not promise it.
func (a *Analyzer) mergeBranchValueTypes(left, right Type) Type {
	if len(a.programRegions) != 0 && !IsInvalidType(left) && !IsInvalidType(right) &&
		SameType(left, right) && a.typeIsProgramLivedCached(left) && !a.typeIsProgramLivedCached(right) {
		return right
	}
	return MergeTypes(left, right)
}

// branchValue is one expression a value may come from, and the scope its names are read in.
type branchValue struct {
	value ast.Expr
	scope *Scope
}

// branchValues lists what value may yield when it chooses between branches or ends a block, or
// nil for any other expression. A branch that always leaves yields nothing.
func (a *Analyzer) branchValues(value ast.Expr) []branchValue {
	switch n := value.(type) {
	case *ast.ParenExpr:
		return a.branchValues(n.Inner)
	case *ast.CanExpr:
		return a.branchValues(n.Expr)
	case *ast.ExprBlock:
		if scope := a.valueBlockScopes[n]; n.Value != nil && scope != nil {
			return []branchValue{{n.Value, scope}}
		}
	case *ast.TernaryExpr:
		return []branchValue{{n.Value, a.currentScope}, {n.Alt, a.currentScope}}
	case *ast.TryExpr:
		return a.recoveredValues(n.Value, n.Fallback)
	case *ast.GetExpr:
		return a.recoveredValues(n.Value, n.Fallback)
	case *ast.UnwrapElseExpr:
		return a.recoveredValues(n.Value, n.Fallback)
	case *ast.MatchExpr:
		var tails []branchValue
		for _, arm := range n.Arms {
			tails = a.appendArmTail(tails, arm.Body)
		}
		return tails
	case *ast.CatchExpr:
		tails := a.appendArmTail(nil, n.Success.Body)
		for _, arm := range n.Arms {
			tails = a.appendArmTail(tails, arm.Body)
		}
		return tails
	}
	return nil
}

func (a *Analyzer) recoveredValues(value, fallback ast.Expr) []branchValue {
	if fallback == nil {
		return nil
	}
	return []branchValue{{value, a.currentScope}, {fallback, a.currentScope}}
}

func (a *Analyzer) appendArmTail(tails []branchValue, body []ast.Stmt) []branchValue {
	if len(body) == 0 {
		return tails
	}
	tail, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok || tail == nil {
		return tails
	}
	if record, recorded := a.valueMatchArmTails[tail]; recorded {
		return append(tails, branchValue{tail.Expr, record.scope})
	}
	return tails
}

// checkProgramRegionBranchStore checks a store into a program-lived region branch by branch. A
// choice takes its type from the slot or from one branch, so the region of that type says
// nothing about the others. It reports whether value has branches.
func (a *Analyzer) checkProgramRegionBranchStore(targetExpr, value ast.Expr, targetType Type, declarationScope *Scope, paramViews bool) bool {
	branches := a.branchValues(value)
	savedScope := a.currentScope
	defer func() { a.currentScope = savedScope }()
	for _, branch := range branches {
		a.currentScope = branch.scope
		a.checkNestedRegionStore(targetExpr, branch.value, targetType, a.exprType(branch.value), declarationScope, paramViews)
	}
	return len(branches) != 0
}
