package semantic

import (
	"maps"
	"slices"
	"strconv"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// recordAffineMatchPatternBindings records the ownership source for binders introduced by an
// enum match arm.  Region/value provenance deliberately resolves a payload through the original
// constructor expression, but affine ownership is different: the arm binder owns the field in the
// matched value.  Keeping the source as a projection of the scrutinee lets `move binder` clear the
// same affine path that the aggregate tracker registered (for example, `job.thread`).
func (a *Analyzer) recordAffineMatchPatternBindings(pattern ast.MatchPattern, expected Type, valueExpr ast.Expr, scope *Scope) {
	if a == nil || pattern == nil || expected == nil || scope == nil {
		return
	}
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	a.recordAffineMatchPatternBindingsInScope(pattern, expected, valueExpr, scope)
}

// markAffineScrutinee starts an arm of a match over an affine enum, which takes VALUE
// apart. The arm settles it at its end, through consumeAffineScrutinee.
func (a *Analyzer) markAffineScrutinee(value ast.Expr, valueType Type) {
	if !a.containsAffineHandleValues(valueType, map[string]bool{}) {
		return
	}
	if key, ok := a.lookupAffineValueKey(value); ok && a.currentAffineValues != nil {
		state := a.currentAffineValues[key]
		state.Matched = true
		a.currentAffineValues[key] = state
	}
}

// consumeAffineScrutinee ends that arm in AFTER, the arm's final flow state: the matched
// value is consumed unless the arm gave the variable a new one. An arm that runs to its end
// must have used every payload it can hold.
func (a *Analyzer) consumeAffineScrutinee(value ast.Expr, body []ast.Stmt, after map[affineValueKey]affineValueState, reason string) {
	key, ok := a.lookupAffineValueKey(value)
	if !ok {
		return
	}
	state := after[key]
	if !state.Matched {
		return
	}
	state.Matched = a.currentAffineValues[key].Matched // An enclosing arm may match it too.
	after[key] = state
	entry := a.currentAffineValues
	a.currentAffineValues = after
	if !blockDefinitelyExits(body) {
		a.reportUnconsumedProtocolValuesWhere(func(owed affineValueKey) bool {
			return owed.Root == key.Root && affinePathContains(key.Path, owed.Path)
		})
	}
	a.recordAffineConsumption(key, reason)
	a.currentAffineValues = entry
}

// variantsTakenBy lists the variants an arm can run for: the one its pattern names, or every
// one that EARLIER, the unguarded patterns before it, leaves to a wildcard.
func variantsTakenBy(pattern ast.MatchPattern, enumType *EnumType, earlier []ast.MatchPattern) []*EnumVariant {
	switch p := pattern.(type) {
	case *ast.MatchVariantPattern:
		if variant, ok := enumType.Variant(p.Variant); ok && p.EnumName == enumType.Name {
			return []*EnumVariant{variant}
		}
	case *ast.MatchWildcardPattern:
		remaining := make([]*EnumVariant, 0, len(enumType.Variants))
		for _, variant := range enumType.Variants {
			if !slices.ContainsFunc(earlier, func(taken ast.MatchPattern) bool { return patternTakesVariant(taken, variant) }) {
				remaining = append(remaining, variant)
			}
		}
		return remaining
	}
	return nil
}

// patternTakesVariant reports whether PATTERN matches every value of VARIANT: it names the
// variant and tests none of its payloads.
func patternTakesVariant(pattern ast.MatchPattern, variant *EnumVariant) bool {
	switch p := pattern.(type) {
	case *ast.MatchOrPattern:
		return slices.ContainsFunc(p.Options, func(option ast.MatchPattern) bool { return patternTakesVariant(option, variant) })
	case *ast.MatchVariantPattern:
		return p.Variant == variant.Name && !slices.ContainsFunc(p.Args, func(argument ast.MatchPatternArg) bool {
			switch argument.Pattern.(type) {
			case nil, *ast.MatchWildcardPattern, *ast.MatchBindPattern:
				return false
			}
			return true
		})
	}
	return false
}

// refineAffineEnumVariants drops the affine leaf obligations of every variant but VARIANTS in
// the current arm's cloned flow state. An enum owns only the payload of its active
// tag; registering every variant's fields at the enum root is necessary before a
// match, but treating all of them as simultaneously live inside one refined arm
// falsely reports leaks for payloads that cannot exist on that path.
func (a *Analyzer) refineAffineEnumVariants(valueExpr ast.Expr, enumType *EnumType, variants []*EnumVariant) {
	if len(variants) == 0 {
		return
	}
	scrutineeKey, ok := a.lookupAffineValueKey(valueExpr)
	if !ok || scrutineeKey.Root == nil {
		return
	}
	allPaths := a.protocolLiveLeafPaths(enumType, "", map[string]bool{})
	activePaths := map[string]Type{}
	for _, variant := range variants {
		maps.Copy(activePaths, a.affineEnumVariantLivePaths(enumType, variant))
	}
	for path := range allPaths {
		if _, active := activePaths[path]; active {
			continue
		}
		key := affineValueKey{Root: scrutineeKey.Root, Path: joinAffinePath(scrutineeKey.Path, path)}
		state, tracked := a.currentAffineValues[key]
		if !tracked {
			continue
		}
		state.LiveProtocolType = nil
		state.LiveProtocolDescription = ""
		a.currentAffineValues[key] = state
	}
}

func (a *Analyzer) affineEnumVariantLivePaths(enumType *EnumType, variant *EnumVariant) map[string]Type {
	paths := map[string]Type{}
	if a == nil || enumType == nil || variant == nil {
		return paths
	}
	for _, field := range enumType.Common {
		if !a.containsTrackedProtocolCarrierValues(field.Type, map[string]bool{}) {
			continue
		}
		for childPath, liveType := range a.protocolLiveLeafPaths(field.Type, field.Name, map[string]bool{}) {
			paths[joinAffinePath("", childPath)] = liveType
		}
	}
	for i, payloadType := range variant.Payload {
		label := variant.OwnedPayloadName(i)
		if !a.containsTrackedProtocolCarrierValues(payloadType, map[string]bool{}) {
			continue
		}
		for childPath, liveType := range a.protocolLiveLeafPaths(payloadType, label, map[string]bool{}) {
			paths[joinAffinePath("", childPath)] = liveType
		}
	}
	return paths
}

func (a *Analyzer) recordAffineMatchPatternBindingsInScope(pattern ast.MatchPattern, expected Type, valueExpr ast.Expr, scope *Scope) {
	if pattern == nil || expected == nil || scope == nil {
		return
	}
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern, *ast.MatchStringLiteralPattern, *ast.MatchLiteralPattern, *ast.MatchRangePattern:
		return
	case *ast.MatchBindPattern:
		if p.Name == "" || p.Name == "_" {
			return
		}
		sym, ok := scope.Lookup(p.Name)
		if !ok || sym == nil || !a.containsAffineHandleValues(expected, map[string]bool{}) || valueExpr == nil {
			return
		}
		if _, ok := a.lookupAffineValueKey(valueExpr); !ok {
			return
		}
		if a.currentValueBindings == nil {
			a.currentValueBindings = map[*Symbol]ast.Expr{}
		}
		a.currentValueBindings[sym] = valueExpr
		return
	case *ast.MatchOrPattern:
		// The analyzer uses the first alternative as the shared binding shape.
		if len(p.Options) != 0 {
			a.recordAffineMatchPatternBindingsInScope(p.Options[0], expected, valueExpr, scope)
		}
		return
	case *ast.MatchStructPattern:
		fields, orderedArgs, ok := a.resolveMatchStructPattern(p, expected)
		if !ok {
			return
		}
		for i, arg := range orderedArgs {
			if arg == nil || i >= len(fields) {
				continue
			}
			fieldExpr := affineMatchFieldExpr(valueExpr, fields[i].Name, arg.Position)
			a.recordAffineMatchPatternBindingsInScope(arg.Pattern, fields[i].Type, fieldExpr, scope)
		}
		return
	case *ast.MatchListPattern:
		elemType, ok := SequenceMatchElementType(expected)
		if !ok {
			return
		}
		for i, elem := range p.Elems {
			if _, isRest := elem.(*ast.MatchRestPattern); isRest {
				continue
			}
			indexExpr := affineMatchIndexExpr(valueExpr, i, elem.Pos())
			a.recordAffineMatchPatternBindingsInScope(elem, elemType, indexExpr, scope)
		}
		return
	case *ast.MatchVariantPattern:
		variantType, _, ok := resolveMatchableEnumType(expected)
		if !ok || variantType == nil {
			return
		}
		variant, ok := variantType.Variant(p.Variant)
		if !ok || variant == nil {
			return
		}
		orderedArgs := a.resolveMatchPatternArgs(p, variant, variantType.Name+"."+variant.Name, true)
		for i, arg := range orderedArgs {
			if arg == nil || i >= len(variant.Payload) {
				continue
			}
			label := variant.OwnedPayloadName(i)
			fieldExpr := affineMatchFieldExpr(valueExpr, label, arg.Position)
			a.recordAffineMatchPatternBindingsInScope(arg.Pattern, variant.Payload[i], fieldExpr, scope)
		}
	}
}

// enumPayloadCarriesProtocol reports whether LABEL names a must-consume payload of some
// variant. Only a match arm's binder projects a payload from an enum value, so the arm
// has already established the variant.
func (a *Analyzer) enumPayloadCarriesProtocol(enumType *EnumType, label string) bool {
	for _, variant := range enumType.Variants {
		for i, payloadType := range variant.Payload {
			if variant.OwnedPayloadName(i) == label && a.containsTrackedProtocolCarrierValues(payloadType, map[string]bool{}) {
				return true
			}
		}
	}
	return false
}

func affineMatchFieldExpr(object ast.Expr, field string, pos lexer.Pos) ast.Expr {
	if object == nil || field == "" {
		return nil
	}
	return &ast.FieldExpr{Position: pos, Object: object, Field: field}
}

func affineMatchIndexExpr(object ast.Expr, index int, pos lexer.Pos) ast.Expr {
	if object == nil {
		return nil
	}
	return &ast.IndexExpr{Position: pos, Object: object, Index: &ast.IntLit{Position: pos, Value: strconv.Itoa(index)}}
}

func matchPatternHasNamedBinding(pattern ast.MatchPattern) bool {
	switch p := pattern.(type) {
	case *ast.MatchBindPattern:
		return p.Name != "" && p.Name != "_"
	case *ast.MatchTuplePattern:
		for _, elem := range p.Elems {
			if matchPatternHasNamedBinding(elem) {
				return true
			}
		}
	case *ast.MatchListPattern:
		for _, elem := range p.Elems {
			if matchPatternHasNamedBinding(elem) {
				return true
			}
		}
	case *ast.MatchOrPattern:
		for _, option := range p.Options {
			if matchPatternHasNamedBinding(option) {
				return true
			}
		}
	case *ast.MatchStructPattern:
		if p.As != "" {
			return true
		}
		for _, arg := range p.Args {
			if matchPatternHasNamedBinding(arg.Pattern) {
				return true
			}
		}
	case *ast.MatchVariantPattern:
		if p.As != "" {
			return true
		}
		for _, arg := range p.Args {
			if matchPatternHasNamedBinding(arg.Pattern) {
				return true
			}
		}
	case *ast.MatchRestPattern:
		return p.Name != "" && p.Name != "_"
	}
	return false
}

func (a *Analyzer) matchVariantPatternBindsAffinePayload(pattern *ast.MatchVariantPattern, variant *EnumVariant) bool {
	if a == nil || pattern == nil || variant == nil {
		return false
	}
	orderedArgs := pattern.ResolvedArgs
	if len(orderedArgs) != len(variant.Payload) {
		orderedArgs = a.resolveMatchPatternArgs(pattern, variant, pattern.EnumName+"."+variant.Name, true)
	}
	for i, arg := range orderedArgs {
		if arg == nil || i >= len(variant.Payload) || !a.containsAffineHandleValues(variant.Payload[i], map[string]bool{}) {
			continue
		}
		if matchPatternHasNamedBinding(arg.Pattern) {
			return true
		}
	}
	return false
}
