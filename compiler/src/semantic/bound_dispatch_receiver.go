package semantic

import "elisacore/src/ast"

// acceptsReferencedDispatchReceiver reports whether a call argument is the receiver of a
// protocol method reached through a bound type parameter, passed by reference to a method
// that takes `self` by value.
//
// `r.val()` with `r: mutable R&` and `R: Reader` is rewritten to `R.val(r)`, so the
// receiver keeps its reference type and the backend loads through it. In the generic body
// `self: Self` is still a type parameter and accepts the reference; once a specialization
// binds `Self` to a concrete struct the same receiver must still be accepted. A receiver
// holding affine values stays rejected: loading it would copy a value that must not be
// duplicated.
func (a *Analyzer) acceptsReferencedDispatchReceiver(call *ast.CallExpr, argIndex int, expected, actual Type) bool {
	if argIndex != 0 || !a.isBoundTypeParamDispatch(call.Func) {
		return false
	}
	if _, expectsReference := expected.(*RefType); expectsReference {
		return false
	}
	reference, ok := actual.(*RefType)
	if !ok || reference == nil {
		return false
	}
	return !a.containsAffineHandleValues(reference.Elem, map[string]bool{}) && AssignableTo(expected, reference.Elem)
}

// isBoundTypeParamDispatch reports whether callee is `T.method` (optionally specialized)
// where T is a generic parameter of the current function with a protocol bound.
func (a *Analyzer) isBoundTypeParamDispatch(callee ast.Expr) bool {
	if specialized, ok := callee.(*ast.SpecializeExpr); ok {
		callee = specialized.Operand
	}
	field, ok := callee.(*ast.FieldExpr)
	if !ok || field == nil || a.currentFuncDecl == nil {
		return false
	}
	owner, ok := field.Object.(*ast.Ident)
	if !ok || owner == nil {
		return false
	}
	for _, param := range a.currentFuncDecl.GenericParams {
		if param.Name == owner.Name && param.InterfaceBound != "" {
			return true
		}
	}
	return false
}
