package semantic

import "elisacore/src/ast"

// takeApartMatchedOwner makes an arm owe the must-consume payloads of VALUE that it can run
// for. EARLIER holds the unguarded patterns before it.
func (a *Analyzer) takeApartMatchedOwner(pattern ast.MatchPattern, enumType *EnumType, value ast.Expr, earlier []ast.MatchPattern, scope *Scope) {
	if callResult(value) {
		a.reportSkippedMatchOwner(pattern, enumType, earlier)
	}
	a.refineAffineEnumVariants(value, enumType, variantsTakenBy(pattern, enumType, earlier))
	// A payload binder is an ownership alias of the matched enum's affine field. Resolve it
	// only after installing the packed-variant view so the source projection (for example,
	// `job.thread`) uses the refined payload type rather than the enum's common-field table.
	a.recordAffineMatchPatternBindings(pattern, enumType, value, scope)
}

func callResult(value ast.Expr) bool {
	switch n := value.(type) {
	case *ast.ParenExpr:
		return callResult(n.Inner)
	case *ast.MoveExpr:
		return callResult(n.Operand)
	case *ast.TryExpr:
		return callResult(n.Value)
	case *ast.CallExpr:
		return true
	}
	return false
}

// reportSkippedMatchOwner refuses an arm that leaves a must-consume payload of a call's
// result without a name: no variable owes it.
func (a *Analyzer) reportSkippedMatchOwner(pattern ast.MatchPattern, enumType *EnumType, earlier []ast.MatchPattern) {
	var skipped Type
	if _, rest := pattern.(*ast.MatchWildcardPattern); rest {
		for _, variant := range variantsTakenBy(pattern, enumType, earlier) {
			if skipped = a.firstOwner(variant.Payload); skipped != nil {
				break
			}
		}
	} else {
		skipped = a.skippedPayloadOwner(pattern, enumType)
	}
	if skipped != nil {
		a.errorf(pattern.Pos(), "%s left unnamed by this match arm must be consumed; bind it to a name", a.protocolLeakDescription(skipped))
	}
}

// skippedPayloadOwner returns the type of a must-consume value inside EXPECTED that PATTERN
// passes over, or nil.
func (a *Analyzer) skippedPayloadOwner(pattern ast.MatchPattern, expected Type) Type {
	switch p := pattern.(type) {
	case nil, *ast.MatchWildcardPattern:
		return a.firstOwner([]Type{expected})
	case *ast.MatchBindPattern:
		if p.Name == "_" {
			return a.firstOwner([]Type{expected})
		}
	case *ast.MatchOrPattern:
		for _, option := range p.Options {
			if skipped := a.skippedPayloadOwner(option, expected); skipped != nil {
				return skipped
			}
		}
	case *ast.MatchStructPattern:
		if fields, arguments, ok := a.resolveMatchStructPattern(p, expected); ok && p.As == "" {
			types := make([]Type, len(fields))
			for i, field := range fields {
				types[i] = field.Type
			}
			return a.skippedArgumentOwner(arguments, types)
		}
	case *ast.MatchVariantPattern:
		enumType, _, ok := resolveMatchableEnumType(expected)
		if !ok || p.As != "" {
			return nil
		}
		if variant, ok := enumType.Variant(p.Variant); ok {
			return a.skippedArgumentOwner(p.ResolvedArgs, variant.Payload)
		}
	}
	return nil
}

func (a *Analyzer) skippedArgumentOwner(arguments []*ast.MatchPatternArg, types []Type) Type {
	for i, expected := range types {
		var pattern ast.MatchPattern
		if i < len(arguments) && arguments[i] != nil {
			pattern = arguments[i].Pattern
		}
		if skipped := a.skippedPayloadOwner(pattern, expected); skipped != nil {
			return skipped
		}
	}
	return nil
}

func (a *Analyzer) firstOwner(types []Type) Type {
	for _, candidate := range types {
		for _, owner := range a.protocolLiveLeafPaths(candidate, "", map[string]bool{}) {
			return owner
		}
	}
	return nil
}
