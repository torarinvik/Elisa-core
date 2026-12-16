package semantic

import "elisacore/src/ast"

// typedSliceLengthTerm mirrors the unsigned clamp used to lower slices
// of fixed arrays and typed views. Lowering compares both bounds as usize.
func (tr *smtTranslator) typedSliceLengthTerm(expr ast.Expr, env map[string]string) (string, bool) {
	if tr.a == nil {
		return "", false
	}
	expr = stripOptimizationParens(expr)
	if id, ok := expr.(*ast.Ident); ok {
		if tr.envBindsRoot(id, env) || tr.calleeBodyDepth != 0 {
			return "", false
		}
		init, ok := tr.a.immutableLocalSliceInit(id, true)
		if !ok {
			return "", false
		}
		expr = init
	}
	slice, ok := expr.(*ast.SliceExpr)
	if !ok || slice == nil || slice.Start == nil || slice.End == nil {
		return "", false
	}
	var length string
	switch source := stripRefForBounds(tr.a.exprType(slice.Object)).(type) {
	case *ArrayType:
		if !source.HasConstSize || source.ConstSize < 0 {
			return "", false
		}
		length = smtInt(source.ConstSize)
	case *ViewType:
		// Only use an existing by-value header. Two slices with identical
		// bounds can still differ when their source lengths differ.
		base, named := stripOptimizationParens(slice.Object).(*ast.Ident)
		if !named {
			return "", false
		}
		if _, byValue := tr.a.exprType(base).(*ViewType); !byValue {
			return "", false
		}
		length, ok = tr.arrayLenSymForAnyElem(base, env)
		if !ok {
			return "", false
		}
		tr.lenDecls[length] = true
	default:
		return "", false
	}
	if _, ok := stripRefForBounds(tr.a.exprType(slice)).(*ViewType); !ok {
		return "", false
	}
	boundTerm := func(bound ast.Expr) (string, bool) {
		signed, bits, known := smtIntWidthSign(tr.a.exprType(bound))
		if !known || bits != 64 {
			return "", false
		}
		value, ok := tr.termEnv(bound, env)
		if ok && signed {
			// A negative index has a large unsigned bit pattern before
			// clamping. In particular, an end of -1 includes the last item.
			return smtModTerm(value, smtPow2(bits)), true
		}
		return value, ok
	}
	start, ok := boundTerm(slice.Start)
	if !ok {
		return "", false
	}
	end, ok := boundTerm(slice.End)
	if !ok {
		return "", false
	}
	clamp := func(bound string) string {
		return "(ite (> " + bound + " " + length + ") " + length + " " + bound + ")"
	}
	lo, hi := clamp(start), clamp(end)
	return "(ite (< " + hi + " " + lo + ") 0 (- " + hi + " " + lo + "))", true
}
