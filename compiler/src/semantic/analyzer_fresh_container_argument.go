package semantic

import "elisacore/src/ast"

// bindFreshContainerArgumentRegion handles a container built by a call and handed straight to
// a callee that grows it by value: `packed(header(1), value)`. Bound to a local first, the
// container would be built in the region that is active here and the callee would grow it
// there. The nested form means the same, so the callee's inferred region for that parameter
// is bound to that region before the argument is analyzed, and the inner call then
// builds its result there. Reports whether it bound the region.
func (a *Analyzer) bindFreshContainerArgumentRegion(callee *FuncType, expected Type, argument ast.Expr, bindings map[string]Type, regionBindings map[string]string) bool {
	if _, built := unwrapParenForRegionPoly(argument).(*ast.CallExpr); !built {
		return false
	}
	container, ok := expected.(*DArrayType)
	if !ok || container == nil || container.Region == "" || !containsString(callee.InferredRegionParams, container.Region) {
		return false
	}
	if _, bound := regionBindings[container.Region]; bound {
		return false
	}
	if _, bound := bindings[container.Region]; bound {
		return false
	}
	ambient, found := a.regionPolymorphicCallerRegionArg()
	if !found {
		return false
	}
	region, named := ambient.(*ast.Ident)
	if !named || region == nil {
		return false
	}
	regionBindings[container.Region] = region.Name
	return true
}
