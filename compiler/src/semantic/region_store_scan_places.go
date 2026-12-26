package semantic

import (
	"elisacore/src/ast"
	"slices"
)

// storeScanTypeKeepsNoBorrow: a value of type t can hold no storage of anybody else, neither as a
// reference or view nor as an address in a number.
func (a *Analyzer) storeScanTypeKeepsNoBorrow(t Type) bool {
	return t != nil && !a.containsTypeParamCached(t) && storeFlowPointerFreeReturn(t, map[Type]bool{}) &&
		a.storeScanHoldsNoRegionStorage(t) && !a.storeScanTypeMayEncodeAddress(t, map[Type]bool{})
}

// storeScanPlaceKeepsNoBorrow: whatever is assigned to place (`table.length <- rows.count.u32()`),
// its declared type leaves room for no borrow.
func (a *Analyzer) storeScanPlaceKeepsNoBorrow(decl *ast.FuncDecl, place ast.Expr) bool {
	placeType, known := a.storeScanExprType(decl, storeScanUnwrap(place))
	return known && a.storeScanTypeKeepsNoBorrow(placeType)
}

// storeScanGrowthKeepsNoBorrow: `list.push(x)` and `list.extend(xs)` on a builtin list whose
// elements can hold no borrow keep nothing of what they are given.
func (a *Analyzer) storeScanGrowthKeepsNoBorrow(decl *ast.FuncDecl, method *ast.FieldExpr) bool {
	if method.Field != "push" && method.Field != "extend" {
		return false
	}
	listType, known := a.storeScanExprType(decl, storeScanUnwrap(method.Object))
	if !known || listType == nil {
		return false
	}
	list, ok := stripRefForBounds(listType).(*DArrayType)
	return ok && list != nil && a.storeScanTypeKeepsNoBorrow(list.Elem)
}

// storeScanIsBuiltinClone: call copies its argument (`rows.clone()`, once analyzed `clone(rows)`)
// and so stores nothing in it. A call inside the argument is judged by itself.
func (a *Analyzer) storeScanIsBuiltinClone(call *ast.CallExpr) bool {
	callee, ok := cloneCallIdent(call)
	return ok && len(call.Args) == 1 &&
		(a.cloneMethodCallees[callee] || a.isCompilerBuiltinHelperCall(call, "clone") || a.callNameIsUnshadowed("clone"))
}

// storeScanEnumPayloads returns the payloads of an enum value that is built where it stands
// (`Statement.Assign(target, value)`).
func (a *Analyzer) storeScanEnumPayloads(decl *ast.FuncDecl, value ast.Expr) ([]ast.Expr, bool) {
	call, ok := stripParenExpr(value).(*ast.CallExpr)
	if !ok || call == nil || !a.isEnumVariantConstructorCall(call) {
		return nil, false
	}
	enum := rootIdentExpr(call.Func)
	if enum == nil || a.storeFlowBinderIndexFor(decl).binderNames()[enum.Name] ||
		slices.ContainsFunc(decl.Params, func(param ast.ParamDecl) bool { return param.Name == enum.Name }) {
		return nil, false
	}
	return returnBorrowCallArgs(call), true
}

// storeScanIsFreshAggregate: arg is a record or an enum value that is built where it is passed, so
// that nobody else has it.
func (a *Analyzer) storeScanIsFreshAggregate(decl *ast.FuncDecl, arg ast.Expr) bool {
	if record, ok := stripParenExpr(arg).(*ast.StructLitExpr); ok {
		return record != nil
	}
	_, built := a.storeScanEnumPayloads(decl, arg)
	return built
}
