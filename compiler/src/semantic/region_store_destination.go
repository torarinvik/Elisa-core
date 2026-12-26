package semantic

import (
	"slices"

	"elisacore/src/ast"
)

// A list, dict or set that an expression writes out is built where it is stored: in the region of
// the place it is assigned to, as a pushed value is built in its container's region. The region
// around the assignment may be the function's own, which is freed when the function returns.
// Analysis and code generation both ask here, so that they choose the same region.

// BuildsStorage reports whether value can yield storage that value writes out itself, a literal or
// a comprehension, alone or inside a struct, a tuple, an enum value or a branch. isConstructor
// tells the calls that construct an enum value.
func BuildsStorage(value ast.Expr, isConstructor func(*ast.CallExpr) bool) bool {
	builds := func(part ast.Expr) bool { return BuildsStorage(part, isConstructor) }
	switch n := unwrapParenForRegionPoly(value).(type) {
	case nil:
		return false
	case *ast.ListLitExpr:
		return len(n.Elems) != 0
	case *ast.ListComprehensionExpr:
		return true
	case *ast.StructLitExpr:
		return slices.ContainsFunc(n.Args, builds)
	case *ast.RecordUpdateExpr:
		return builds(n.Base) || slices.ContainsFunc(n.Args, builds)
	case *ast.TupleExpr:
		return slices.ContainsFunc(n.Elems, builds)
	case *ast.CallExpr:
		return isConstructor(n) && slices.ContainsFunc(n.Args, builds)
	default:
		return slices.ContainsFunc(yieldedValues(n, true), builds)
	}
}

// PlaceRoot returns the name that the place expr starts at, or nil.
func PlaceRoot(expr ast.Expr) *ast.Ident { return rootIdentExpr(expr) }

// ReferredRegion returns the one of regionParams that holds what a reference of type t refers to,
// or "" when t names none of them.
func ReferredRegion(t Type, regionParams []string) string {
	region := ""
	for region == "" {
		switch n := t.(type) {
		case *RefType:
			if n == nil {
				return ""
			}
			region, t = n.Region, n.Elem
		case *StructType:
			if n == nil || n.RegionOwner == "" {
				return ""
			}
			region = n.RegionOwner
		default:
			return ""
		}
	}
	if !slices.Contains(regionParams, region) {
		return ""
	}
	return region
}

func (a *Analyzer) buildsStorage(value ast.Expr) bool {
	return BuildsStorage(value, a.callIsInlineEnumConstructor)
}

// enterStoreDestination makes the region of target the allocation destination of value, where value
// writes out storage and the region is a parameter of the function, and returns the call that
// restores the previous one.
func (a *Analyzer) enterStoreDestination(target, value ast.Expr, targetType Type) func() {
	if a.currentFuncDecl == nil || !a.buildsStorage(value) {
		return func() {}
	}
	region := a.destinationPlaceRegion(target, targetType)
	if region == "" || !a.lookupRegionParam(region) {
		return func() {}
	}
	// A reference whose region the program does not name supplies none for a new container.
	if a.currentAllocExpr == nil && containsString(a.currentFuncDecl.InferredRegionParams, region) {
		return func() {}
	}
	saved := a.currentAllocExpr
	a.currentAllocExpr = &ast.Ident{Position: value.Pos(), Name: region}
	return func() { a.currentAllocExpr = saved }
}

// checkAssignedStorage refuses the assignment n where its value lies in a region that ends before
// the place it is stored in, reading the value in the region it was built in.
func (a *Analyzer) checkAssignedStorage(n *ast.AssignStmt, targetType, valueType Type, targetRegion string) {
	defer a.enterStoreDestination(n.Target, n.Value, targetType)()
	saved := a.assignedValue
	a.assignedValue = n.Value
	defer func() { a.assignedValue = saved }()
	a.checkStoredRegionContainerEscapeInto(n.Value, valueType, targetRegion)
}
