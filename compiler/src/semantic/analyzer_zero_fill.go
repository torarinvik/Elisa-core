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
		if spelling == "zeroed" && a.zeroedDeclarationName != "" && a.zeroedPlaceholderExpected != nil && SameType(expected, a.zeroedPlaceholderExpected) {
			a.rejectZeroedDeclaration(expr, expected)
			return false
		}
		a.errorf(expr.Pos(), "cannot initialize %s from `%s`: its zero representation may contain a non-null reference; provide a valid value or use an optional reference", expected, spelling)
		return false
	}
	a.checkPrivateZeroedType(expected, expr.Pos(), make(map[Type]bool))
	a.dischargeZeroedFieldRefinements(expected, expr.Pos())
	return true
}

// rejectZeroedDeclaration reports a local declared `= zeroed` whose type has no valid zero:
// a non-null reference by name, anything else (a generic placeholder or an aggregate) by the
// first field whose zero is invalid.
func (a *Analyzer) rejectZeroedDeclaration(expr ast.Expr, expected Type) {
	name := a.zeroedDeclarationName
	if ref, ok := StripAggregateStateType(expected).(*RefType); ok && ref != nil && ref.State == RefStateNonNull {
		a.errorf(expr.Pos(), "cannot initialize non-null reference %q from zeroed; provide a valid reference, or use an optional reference initialized to null", name)
		return
	}
	a.errorf(expr.Pos(), "cannot initialize aggregate %q from zeroed: field %q requires a valid non-null value; initialize it explicitly or make the field optional", name, a.zeroedInvalidFieldName(expected))
}

// zeroedInvalidFieldName names the first field of t whose zero is invalid: a struct or tuple
// field, or the type parameter itself for a generic placeholder.
func (a *Analyzer) zeroedInvalidFieldName(t Type) string {
	t = StripAggregateStateType(t)
	if param, ok := t.(*TypeParamType); ok && param != nil {
		return param.Name
	}
	if fields, ok := a.resolvedStructFields(t); ok {
		for _, field := range fields {
			if a.zeroedInvalidRepresentationCountAtDepth(field.Type, 1) != 0 {
				return field.Name
			}
		}
	}
	return ""
}
