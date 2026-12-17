package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"fmt"
	"strconv"
)

func (a *Analyzer) analyzeTopLevelStringMatchPattern(pattern ast.MatchPattern, valueType Type, scope *Scope, index int, armCount int) bool {
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern:
		if index != armCount-1 {
			a.errorf(p.Pos(), "wildcard match arm must be the final arm")
		}
		return true
	case *ast.MatchOrPattern:
		return a.analyzeTopLevelOrPattern(p, func(option ast.MatchPattern, alternativeScope *Scope) bool {
			return a.analyzeTopLevelStringMatchPattern(option, valueType, alternativeScope, index, armCount)
		})
	case *ast.MatchStringLiteralPattern:
		if !isStringMatchableType(valueType) {
			a.errorf(p.Pos(), "match arm expects a string value, got %s", valueType)
		}
		return false
	case *ast.MatchBindPattern:
		a.errorf(p.Pos(), "top-level string match arm must use a string literal or _")
		return false
	case *ast.MatchVariantPattern:
		a.errorf(p.Pos(), "top-level string match arm must use a string literal or _")
		return false
	default:
		a.errorf(pattern.Pos(), "unsupported match pattern %T", pattern)
		return false
	}
}

// analyzeMatchRangePattern validates a docs/122 §5.2 range arm (`'a'..<'z'` /
// `0..=127`): both bounds must be integer/char literals assignable to the scrutinee
// type, analyzed against it so they lower at the scrutinee's width.
func (a *Analyzer) analyzeMatchRangePattern(p *ast.MatchRangePattern, valueType Type) {
	for _, bound := range []ast.Expr{p.Lo, p.Hi} {
		if bound == nil {
			continue
		}
		boundType := a.analyzeValueExpr(bound, valueType)
		if !IsIntegralType(StripAggregateStateType(boundType)) {
			a.errorf(bound.Pos(), "range pattern bound expects an integer or char literal, got %s", boundType)
		} else if !AssignableTo(valueType, boundType) {
			a.errorf(bound.Pos(), "range pattern bound of type %s is not assignable to the matched %s", boundType, valueType)
		}
	}
}

// analyzeTopLevelIntegerMatchPattern validates one arm of an integer `match`. Each arm must be an
// integer-literal pattern (`0xA9:`), a range pattern (`'a'..<'z'`, docs/122 §5.2), or the wildcard
// `_`. The literal is analyzed against the scrutinee type so it lowers at the scrutinee's width (a
// bare `0xA9` becomes a u8 when matching a u8), and must be assignable to it. Returns true for the
// wildcard arm.
func (a *Analyzer) analyzeTopLevelIntegerMatchPattern(pattern ast.MatchPattern, valueType Type, scope *Scope, index int, armCount int) bool {
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern:
		if index != armCount-1 {
			a.errorf(p.Pos(), "wildcard match arm must be the final arm")
		}
		return true
	case *ast.MatchOrPattern:
		return a.analyzeTopLevelOrPattern(p, func(option ast.MatchPattern, alternativeScope *Scope) bool {
			return a.analyzeTopLevelIntegerMatchPattern(option, valueType, alternativeScope, index, armCount)
		})
	case *ast.MatchLiteralPattern:
		armType := a.analyzeValueExpr(p.Value, valueType)
		if !IsIntegralType(StripAggregateStateType(armType)) {
			a.errorf(p.Pos(), "integer match arm expects an integer literal, got %s", armType)
		} else if !AssignableTo(valueType, armType) {
			a.errorf(p.Pos(), "integer match arm value of type %s is not assignable to the matched %s", armType, valueType)
		}
		return false
	case *ast.MatchRangePattern:
		a.analyzeMatchRangePattern(p, valueType)
		return false
	case *ast.MatchStringLiteralPattern:
		a.errorf(p.Pos(), "top-level integer match arm must use an integer literal or _")
		return false
	case *ast.MatchBindPattern:
		a.errorf(p.Pos(), "top-level integer match arm must use an integer literal or _")
		return false
	case *ast.MatchVariantPattern:
		a.errorf(p.Pos(), "top-level integer match arm must use an integer literal or _")
		return false
	default:
		a.errorf(pattern.Pos(), "unsupported match pattern %T", pattern)
		return false
	}
}

func (a *Analyzer) analyzeTopLevelStructMatchPattern(pattern ast.MatchPattern, valueType Type, valueExpr ast.Expr, scope *Scope, index int, armCount int) bool {
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern:
		if index != armCount-1 {
			a.errorf(p.Pos(), "wildcard match arm must be the final arm")
		}
		return true
	case *ast.MatchOrPattern:
		return a.analyzeTopLevelOrPattern(p, func(option ast.MatchPattern, alternativeScope *Scope) bool {
			return a.analyzeTopLevelStructMatchPattern(option, valueType, valueExpr, alternativeScope, index, armCount)
		})
	case *ast.MatchStructPattern:
		fields, orderedArgs, ok := a.resolveMatchStructPattern(p, valueType)
		if !ok {
			return false
		}
		// docs/122 §5.4: `Type(...) as whole` binds the entire matched struct value.
		if p.As != "" {
			sym := &Symbol{Name: p.As, Kind: SymbolLocal, Type: valueType, Node: p, Mutable: false}
			a.defineLocal(sym, p.Pos())
			a.recordPatternBinding(sym, valueExpr)
		}
		for i, arg := range orderedArgs {
			if arg == nil {
				continue
			}
			fieldExpr, restore := a.enterStructPatternField(valueExpr, arg.Position, fields[i].Name)
			a.analyzeNestedMatchPattern(arg.Pattern, fields[i].Type, fieldExpr, scope)
			restore()
		}
		return false
	case *ast.MatchBindPattern:
		a.errorf(p.Pos(), "top-level struct match arm must use Struct(...), or _")
		return false
	default:
		a.errorf(pattern.Pos(), "unsupported top-level struct match pattern %T", pattern)
		return false
	}
}
func (a *Analyzer) analyzeTopLevelTupleMatchPattern(pattern ast.MatchPattern, valueType Type, valueExpr ast.Expr, scope *Scope, index int, armCount int) bool {
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern:
		if index != armCount-1 {
			a.errorf(p.Pos(), "wildcard match arm must be the final arm")
		}
		return true
	case *ast.MatchOrPattern:
		return a.analyzeTopLevelOrPattern(p, func(option ast.MatchPattern, alternativeScope *Scope) bool {
			return a.analyzeTopLevelTupleMatchPattern(option, valueType, valueExpr, alternativeScope, index, armCount)
		})
	case *ast.MatchTuplePattern:
		fields, ok := a.resolveMatchTuplePattern(p, valueType)
		if !ok {
			return false
		}
		limit := len(p.Elems)
		if len(fields) < limit {
			limit = len(fields)
		}
		for i := 0; i < limit; i++ {
			fieldExpr, restore := a.enterStructPatternField(valueExpr, p.Elems[i].Pos(), fields[i].Name)
			a.analyzeNestedMatchPattern(p.Elems[i], fields[i].Type, fieldExpr, scope)
			restore()
		}
		return false
	case *ast.MatchBindPattern:
		a.errorf(p.Pos(), "top-level tuple match arm must use a tuple pattern or _")
		return false
	default:
		a.errorf(pattern.Pos(), "unsupported top-level tuple match pattern %T", pattern)
		return false
	}
}
func (a *Analyzer) analyzeTopLevelSequenceMatchPattern(pattern ast.MatchPattern, valueType Type, valueExpr ast.Expr, scope *Scope, index int, armCount int) bool {
	savedScope := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = savedScope }()
	switch p := pattern.(type) {
	case *ast.MatchWildcardPattern:
		if index != armCount-1 {
			a.errorf(p.Pos(), "wildcard match arm must be the final arm")
		}
		return true
	case *ast.MatchOrPattern:
		return a.analyzeTopLevelOrPattern(p, func(option ast.MatchPattern, alternativeScope *Scope) bool {
			return a.analyzeTopLevelSequenceMatchPattern(option, valueType, valueExpr, alternativeScope, index, armCount)
		})
	case *ast.MatchListPattern:
		elemType, ok := SequenceMatchElementType(valueType)
		if !ok {
			a.errorf(p.Pos(), "list pattern requires an array, darray, view, or string-like value, got %s", valueType)
			return false
		}
		for i, elem := range p.Elems {
			if rest, ok := elem.(*ast.MatchRestPattern); ok {
				if i != len(p.Elems)-1 {
					a.errorf(elem.Pos(), "list pattern rest marker must be the final element")
				}
				// docs/122 §5.3: `...rest` binds the unmatched tail as a read-only view.
				if rest.Name != "" {
					restType, ok := RestViewTypeForSequence(valueType, elemType)
					if !ok {
						a.errorf(rest.Pos(), "rest binding requires an array, darray, or view value, got %s", valueType)
						continue
					}
					sym := &Symbol{Name: rest.Name, Kind: SymbolLocal, Type: restType, Node: rest, Mutable: false}
					a.defineLocal(sym, rest.Pos())
					restValue := listPatternRest(valueExpr, rest.Pos(), i)
					a.recordAnalyzedExprType(restValue, restType)
					a.recordPatternBinding(sym, restValue)
				}
				continue
			}
			indexExpr, restore := a.enterListPatternElement(valueExpr, elem.Pos(), i)
			a.analyzeNestedMatchPattern(elem, elemType, indexExpr, scope)
			restore()
		}
		return false
	case *ast.MatchStructPattern:
		if a.analyzeCountMatchPattern(p, valueType) {
			return false
		}
		a.errorf(pattern.Pos(), "unsupported top-level sequence match pattern %T", pattern)
		return false
	case *ast.MatchBindPattern:
		a.errorf(p.Pos(), "top-level sequence match arm must use a list pattern or _")
		return false
	default:
		a.errorf(pattern.Pos(), "unsupported top-level sequence match pattern %T", pattern)
		return false
	}
}
func (a *Analyzer) reportNonExhaustiveStructMatchExpr(pos lexer.Pos, hasWildcard bool) {
	if hasWildcard {
		return
	}
	a.errorf(pos, "non-exhaustive struct match expression; add a final _ arm")
}
func (a *Analyzer) reportNonExhaustiveTupleMatchExpr(pos lexer.Pos, hasWildcard bool) {
	if hasWildcard {
		return
	}
	a.errorf(pos, "non-exhaustive tuple match expression; add a final _ arm")
}
func (a *Analyzer) bindPackedVariantViewAliasForBody(pattern ast.MatchPattern, enumType *EnumType, valueExpr ast.Expr, body []ast.Stmt, scope *Scope) {
	if a == nil || scope == nil || enumType == nil {
		return
	}
	variantPattern, ok := pattern.(*ast.MatchVariantPattern)
	if !ok || variantPattern == nil || variantPattern.EnumName != enumType.Name {
		return
	}
	variant, ok := enumType.Variant(variantPattern.Variant)
	if !ok || variant == nil {
		return
	}
	if !matchBodyReferencesVariantFields(body, valueExpr) && !a.matchVariantPatternBindsAffinePayload(variantPattern, variant) {
		return
	}
	ident, ok := unwrapPackedVariantViewExpr(valueExpr).(*ast.Ident)
	if !ok || ident == nil {
		return
	}
	if _, exists := scope.Symbols[ident.Name]; exists {
		return
	}
	var aliasOf *Symbol
	if scope.Parent != nil {
		aliasOf, _ = scope.Parent.Lookup(ident.Name)
	}
	viewType := &PackedVariantViewType{Enum: enumType, Variant: variant}
	sym := &Symbol{Name: ident.Name, Kind: SymbolLocal, Type: viewType, Node: variantPattern, AliasOf: aliasOf, Mutable: false}
	a.defineLocalInScope(scope, sym, variantPattern.Pos())
	if a.currentPackedVariantViews != nil {
		a.currentPackedVariantViews[sym] = viewType
	}
}

// Resolve scalar constant selectors through the lexical/global symbol table before
// replacing them with typed literals. Local shadows, enum variants and mutable
// storage are never treated as named integer constants.
func (a *Analyzer) resolveIntegerConstantPattern(pattern ast.MatchPattern) ast.MatchPattern {
	var name string
	switch p := pattern.(type) {
	case *ast.MatchBindPattern:
		if p.Binder != "" {
			return pattern
		}
		name = p.Name
	case *ast.MatchVariantPattern:
		if len(p.Args) != 0 || p.As != "" || p.Rest {
			return pattern
		}
		name = p.EnumName + "." + p.Variant
	case *ast.MatchLiteralPattern:
		if !p.Pinned {
			return pattern
		}
		id, ok := stripOptimizationParens(p.Value).(*ast.Ident)
		if !ok {
			return pattern
		}
		name = id.Name
	case *ast.MatchOrPattern:
		options := make([]ast.MatchPattern, len(p.Options))
		for i, option := range p.Options {
			options[i] = a.resolveIntegerConstantPattern(option)
		}
		copy := *p
		copy.Options = options
		return &copy
	default:
		return pattern
	}
	if a.currentScope != nil {
		if local, ok := a.currentScope.Lookup(name); ok && local.Kind != SymbolConst {
			return pattern
		}
	}
	symbol, _, ok := a.lookupVisibleGlobal(name)
	if !ok || symbol == nil || symbol.Kind != SymbolConst || symbol.Mutable {
		return pattern
	}
	signed, width, ok := BitIntInfo(symbol.Type)
	if !ok {
		return pattern
	}
	id := &ast.Ident{Position: pattern.Pos(), Name: name}
	a.analyzeExpr(id)
	value, ok := a.resolvedPrimitiveConstant(id)
	if !ok || value.Kind != ConstInt {
		return pattern
	}
	suffix := fmt.Sprintf("u%d", width)
	spelling := strconv.FormatUint(uint64(value.Int), 10)
	var literal ast.Expr
	if signed {
		suffix = fmt.Sprintf("i%d", width)
		spelling = strconv.FormatInt(value.Int, 10)
		if value.Int < 0 {
			literal = &ast.UnaryExpr{Position: pattern.Pos(), Op: lexer.TOKEN_MINUS, Operand: &ast.IntLit{Position: pattern.Pos(), Value: spelling[1:], Suffix: suffix}}
		}
	}
	if literal == nil {
		literal = &ast.IntLit{Position: pattern.Pos(), Value: spelling, Suffix: suffix}
	}
	a.exemptSynthesizedLiteralSuffix(literal)
	return &ast.MatchLiteralPattern{Position: pattern.Pos(), Value: literal}
}
