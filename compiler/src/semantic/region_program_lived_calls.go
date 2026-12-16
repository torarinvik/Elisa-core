package semantic

import (
	"elisacore/src/ast"
	"slices"
)

// allocateResultIn makes every region-polymorphic call that can yield value allocate in region,
// a program-lived region its destination's type names (docs/128 section 5). The caller's own
// region is freed before such a destination dies. It returns the function that ends the request.
func (a *Analyzer) allocateResultIn(region string, value ast.Expr) func() {
	calls, saved := a.destinationCalls, a.destinationRegion
	a.destinationCalls, a.destinationRegion = resultYieldingCalls(value, nil), region
	return func() { a.destinationCalls, a.destinationRegion = calls, saved }
}

// resultYieldingCalls appends the calls whose result value yields, whole or as the part a
// field or element read selects.
func resultYieldingCalls(value ast.Expr, calls []*ast.CallExpr) []*ast.CallExpr {
	switch e := unwrapParenForRegionPoly(value).(type) {
	case *ast.CallExpr:
		return append(calls, e)
	case *ast.CanExpr:
		return resultYieldingCalls(e.Expr, calls)
	case *ast.FieldExpr:
		return resultYieldingCalls(e.Object, calls)
	case *ast.IndexExpr:
		return resultYieldingCalls(e.Object, calls)
	case *ast.SliceExpr:
		return resultYieldingCalls(e.Object, calls)
	default:
		for _, forwarded := range regionPolyForwardedValues(e) {
			if forwarded != nil {
				calls = resultYieldingCalls(forwarded, calls)
			}
		}
		return calls
	}
}

// allocatesInDestination reports whether call must build its result in the current destination
// region. A callee whose own signature names a program region already places its result there,
// and whatever else it builds belongs in the caller's region, which is reclaimed.
func (a *Analyzer) allocatesInDestination(call *ast.CallExpr, ft *FuncType) bool {
	return a.destinationRegion != "" && slices.Contains(a.destinationCalls, call) &&
		(!a.isProgramRegion(a.destinationRegion) || a.programRegionOf(ft.Return) == "")
}

// bindDestinationRegion gives call the destination region as its hidden allocation region and
// records it, so the escape checks know where the result lives.
func (a *Analyzer) bindDestinationRegion(call *ast.CallExpr, arenaType Type) ast.Expr {
	argument := &ast.Ident{Position: call.Position, Name: a.destinationRegion}
	a.exprTypes[argument] = arenaType
	if a.destinationAllocated == nil {
		a.destinationAllocated = map[*ast.CallExpr]string{}
	}
	a.destinationAllocated[call] = a.destinationRegion
	return argument
}

// programRegionOf names the program-lived region that holds t's own storage or bytes, looking
// through optionals, error unions and tuple fields, or "".
func (a *Analyzer) programRegionOf(t Type) string {
	if len(a.programRegions) == 0 || t == nil {
		return ""
	}
	if region := containerOrEntryRegion(t); a.isProgramRegion(region) {
		return region
	}
	switch tt := t.(type) {
	case *SViewType:
		if a.isProgramRegion(tt.Region) {
			return tt.Region
		}
	case *OptionalType:
		return a.programRegionOf(tt.Value)
	case *ErrorUnionType:
		return a.programRegionOf(tt.Value)
	case *TupleType:
		for _, field := range tt.Fields {
			if region := a.programRegionOf(field.Type); region != "" {
				return region
			}
		}
	}
	return ""
}

// callerThreadedResultRegion names the region a region-polymorphic function passes on to call
// for a result no program-lived destination claimed. Only a program-lived region outlives it,
// so the region matters only to a program that declares one. A callee whose signature says where
// its result lives is not asked for it here.
func (a *Analyzer) callerThreadedResultRegion(call *ast.CallExpr) string {
	if len(a.programRegions) == 0 || a.currentFuncType == nil || !a.currentFuncType.RegionPolymorphic ||
		!a.exprIsRegionPolyResultCarryingRegionData(call, a.exprType(call)) {
		return ""
	}
	if ft := a.regionPolyCalleeFuncType(call); ft.ReturnRegion != "" || a.programRegionOf(ft.Return) != "" || regionParamReturnTypeRegion(ft.Return) != "" {
		return ""
	}
	return regionPolymorphicImplicitParamName
}
