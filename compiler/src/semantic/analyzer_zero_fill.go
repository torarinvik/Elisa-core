package semantic

import "elisacore/src/ast"

// checkZeroFill reports whether a value of type `expected` may be built with every byte zero,
// as `zeroed` builds one and as `[]` builds a fixed-size array (`values: f32[4] = []`), and
// refuses `expr`, spelled `spelling` in the message, where it may not: a protocol state
// needs an authorized constructor, an `sview` a live backing pointer, a reference a non-null
// target, and a private field the code of its own module.
func (a *Analyzer) checkZeroFill(expr ast.Expr, expected Type, spelling string) bool {
	if a.zeroedContainsProtocolState(expected, 0) {
		a.errorf(expr.Pos(), "%s cannot manufacture a protocol state; use an authorized initial constructor", spelling)
		return false
	}
	if a.zeroedTypeContainsSView(expected) {
		a.errorf(expr.Pos(), "`%s` cannot construct an `sview`: every view must have a valid, live backing pointer; use an empty string view or a validated byte-view constructor", spelling)
		return false
	}
	// Generic runtime storage may intentionally use a zeroed inactive slot, but
	// only inside an explicit Unsafe.PointerCast boundary. Keep sview rejected
	// above even there: its backing-pointer invariant is unconditional.
	if a.currentUnsafePointerCastGrantDepth == 0 && a.zeroedTypeHasInvalidRepresentation(expected) && !a.zeroedPlaceholderCanDefer(expected) {
		a.errorf(expr.Pos(), "cannot initialize %s from `%s`: its zero representation may contain a non-null reference; provide a valid value or use an optional reference", expected, spelling)
		return false
	}
	a.checkPrivateZeroedType(expected, expr.Pos(), make(map[Type]bool))
	a.dischargeZeroedFieldRefinements(expected, expr.Pos())
	return true
}
