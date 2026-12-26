package semantic

import (
	"strings"

	"elisacore/src/ast"
)

// storeScanEachHeldPart visits what a local holds once it is bound to value: value itself, or
// each part of a literal (`Link{table: table}`, `[table.rows]`, `(link, 1)`), with the type of
// the place that receives the part, nil where the literal does not say it.
func (a *Analyzer) storeScanEachHeldPart(decl *ast.FuncDecl, value ast.Expr, place Type, visit func(ast.Expr, Type)) {
	switch literal := storeScanUnwrap(value).(type) {
	case nil:
	case *ast.StructLitExpr:
		structure, _ := a.storeScanDeclaredStructLiteralType(decl, literal).(*StructType)
		for i, argument := range literal.Args {
			var field Type
			if structure != nil && i < len(literal.ArgNames) {
				field = storeScanFieldPlace(structure.Fields[literal.ArgNames[i]])
			}
			a.storeScanEachHeldPart(decl, argument, field, visit)
		}
		for _, spread := range literal.Spreads {
			visit(spread, nil)
		}
		if literal.CopyBase != nil {
			visit(literal.CopyBase, nil)
		}
	case *ast.ListLitExpr:
		for _, element := range literal.Elems {
			a.storeScanEachHeldPart(decl, element, nil, visit)
		}
	case *ast.ListComprehensionExpr:
		a.storeScanEachHeldPart(decl, literal.Value, nil, visit)
	case *ast.TupleExpr:
		for _, element := range literal.Elems {
			a.storeScanEachHeldPart(decl, element, nil, visit)
		}
	case *ast.TernaryExpr:
		a.storeScanEachHeldPart(decl, literal.Value, place, visit)
		a.storeScanEachHeldPart(decl, literal.Alt, place, visit)
	default:
		visit(value, place)
	}
}

// storeScanFieldPlace is the type of what a field holds. `table: mutable Table&` says on the
// field, not in its type, that the reference may be written through.
func storeScanFieldPlace(field Field) Type {
	reference, ok := field.Type.(*RefType)
	if !ok || reference == nil || reference.Mutable || !field.Mutable {
		return field.Type
	}
	writable := *reference
	writable.Mutable = true
	return &writable
}

// storeScanMayWriteThrough: a holder of a value of type t can write storage that the value
// shares with where it was taken from. A plain reference and a view that only reads cannot.
func (a *Analyzer) storeScanMayWriteThrough(t Type) bool {
	switch shared := t.(type) {
	case nil:
		return true
	case *RefType:
		return shared.Mutable
	case *ViewType:
		return shared.Mutable
	}
	return a.containsTypeParamCached(t) || a.storeScanSharesCached(t)
}

// storeScanHandsPlace: a local bound to value, or given it to keep, then holds a part of one of
// the places through which it can write.
func (a *Analyzer) storeScanHandsPlace(decl *ast.FuncDecl, idx *storeScanDeclIndex, value ast.Expr, places ...map[string]bool) bool {
	hands := false
	a.storeScanEachHeldPart(decl, value, nil, func(part ast.Expr, place Type) {
		if hands {
			return
		}
		aliases := false
		for _, names := range places {
			aliases = aliases || storeScanMayAliasPlace(idx, part, names)
		}
		if !aliases {
			return
		}
		if place == nil {
			place, _ = a.storeScanDeclaredTypeOf(decl, part)
		}
		hands = a.storeScanMayWriteThrough(place)
	})
	return hands
}

// storeScanReturnsStruct: value is a call that returns a struct by value. The struct is storage
// of its own, which may hold parts of what the call was given.
func (a *Analyzer) storeScanReturnsStruct(value ast.Expr) bool {
	call, ok := storeScanUnwrap(value).(*ast.CallExpr)
	return ok && call != nil && storeScanIsInlineStruct(a.storeScanCallReturnType(call))
}

// storeScanHoldsWritableReference: a value of type t holds, in itself or in a struct that lies
// in it, a reference or a view through which it can write.
func (a *Analyzer) storeScanHoldsWritableReference(t Type, seen map[*StructType]bool) bool {
	switch holder := StripAggregateStateType(stripRefForBounds(t)).(type) {
	case *StructType:
		if holder == nil || seen[holder] {
			return false
		}
		if seen == nil {
			seen = map[*StructType]bool{}
		}
		seen[holder] = true
		for _, field := range holder.Fields {
			switch place := storeScanFieldPlace(field).(type) {
			case *RefType:
				if place.Mutable {
					return true
				}
			case *ViewType:
				if place.Mutable {
					return true
				}
			default:
				if a.storeScanHoldsWritableReference(place, seen) {
					return true
				}
			}
		}
		return false
	case *OptionalType:
		return a.storeScanHoldsWritableReference(holder.Value, seen)
	case *DArrayType:
		return a.storeScanHoldsWritableReference(holder.Elem, seen)
	case *ArrayType:
		return a.storeScanHoldsWritableReference(holder.Elem, seen)
	case *TupleType:
		for _, field := range holder.Fields {
			if reference, ok := field.Type.(*RefType); ok && reference.Mutable || a.storeScanHoldsWritableReference(field.Type, seen) {
				return true
			}
		}
		return false
	}
	return t == nil || a.containsTypeParamCached(t)
}

const storeScanHeldPrefix = "\x00held "

// storeScanHeldTarget names, for storeScanTaint, the parts that a parameter holds as the target.
func storeScanHeldTarget(parameter string) string {
	return storeScanHeldPrefix + parameter
}

func storeScanBeginTarget(targetName string, targets, holders map[string]bool) {
	if holder, held := strings.CutPrefix(targetName, storeScanHeldPrefix); held {
		holders[holder] = true
	} else if targetName != "" {
		targets[targetName] = true
	}
}

// storeScanHolderArgument is the name of a local given to a call as it is, or by its address,
// that holds parts of the target and is none itself; "" for any other argument.
func storeScanHolderArgument(argument ast.Expr, targets, holders map[string]bool) string {
	name, ok := stripAddrAndParens(argument).(*ast.Ident)
	if !ok || name == nil || targets[name.Name] || !holders[name.Name] {
		return ""
	}
	return name.Name
}

// storeScanPatternSource is the value that the patterns of stmt take apart, nil for any other
// statement. (`for row in rows |table|:` binds parts of rows; the names in the bars are those that
// the loop changes.)
func storeScanPatternSource(stmt ast.Stmt) ast.Expr {
	switch binding := stmt.(type) {
	case *ast.MatchStmt:
		return binding.Value
	case *ast.IterForStmt:
		return binding.Source
	case *ast.ParallelForStmt:
		return binding.Source
	case *ast.ExpectPatternStmt:
		return binding.Value
	case *ast.LetDestructureStmt:
		return binding.Value
	case *ast.TupleBindStmt:
		return binding.Value
	case *ast.MoveBindStmt:
		return binding.Value
	}
	return nil
}

// storeScanTargetBinders are the names that the patterns of stmt bind to parts of the target,
// where such a name can write what it is bound to.
func (a *Analyzer) storeScanTargetBinders(decl *ast.FuncDecl, idx *storeScanDeclIndex, stmt ast.Stmt, targets, holders map[string]bool) []string {
	source := storeScanPatternSource(stmt)
	if source == nil || !storeScanMayAliasPlace(idx, source, targets) && !storeScanMayAliasPlace(idx, source, holders) {
		return nil
	}
	reaches := a.storeScanNameMayWrite
	if _, isCall := storeScanUnwrap(source).(*ast.CallExpr); isCall {
		// `link, count = link_of(table)`: a result is storage of its own, which reaches the
		// target only through a reference that it holds.
		reaches = a.storeScanNameHoldsReference
	}
	var names []string
	for _, name := range idx.boundNames(stmt) {
		if reaches(decl, name) {
			names = append(names, name)
		}
	}
	return names
}

func (a *Analyzer) storeScanNameHoldsReference(decl *ast.FuncDecl, name string) bool {
	bound, known := a.storeScanDeclaredTypeOf(decl, &ast.Ident{Name: name})
	return !known || a.storeScanIsOrHoldsWritableReference(bound)
}

func (a *Analyzer) storeScanIsOrHoldsWritableReference(t Type) bool {
	if reference, ok := t.(*RefType); ok && reference.Mutable {
		return true
	}
	return a.storeScanHoldsWritableReference(t, nil)
}

// storeScanParamHoldsReference: what is given for this parameter may hold a reference through
// which decl can write.
func (a *Analyzer) storeScanParamHoldsReference(decl *ast.FuncDecl, index int) bool {
	symbol := a.funcDeclSymbols[decl]
	if symbol == nil {
		return true
	}
	function, ok := symbol.Type.(*FuncType)
	return !ok || function == nil || index >= len(function.Params) || a.storeScanHoldsWritableReference(function.Params[index], nil)
}

// storeScanNameMayWrite: a name bound to a part of some storage can write that storage, or its
// type is not known.
func (a *Analyzer) storeScanNameMayWrite(decl *ast.FuncDecl, name string) bool {
	bound, known := a.storeScanDeclaredTypeOf(decl, &ast.Ident{Name: name})
	return !known || a.storeScanMayWriteThrough(bound)
}

// storeScanTestedNames are the names that `value is Pattern(name, ..)` binds.
func storeScanTestedNames(test *ast.BinaryExpr) []string {
	if test == nil {
		return nil
	}
	variant, ok := storeScanUnwrap(test.Right).(*ast.VariantTestExpr)
	if !ok || variant == nil || variant.Pattern == nil {
		return nil
	}
	return storeFlowPatternBinders(variant.Pattern)
}

// storeScanStoresThroughCall: place starts at the result of a call (`link_of(t).table.rows`), and
// a store into it may reach a part of the target that the call was given.
func (a *Analyzer) storeScanStoresThroughCall(decl *ast.FuncDecl, idx *storeScanDeclIndex, place ast.Expr, targets, holders map[string]bool) bool {
	call, _ := storeScanCallResultField(place)
	if call == nil || !a.storeScanHandsPlace(decl, idx, call, targets, holders) {
		return false
	}
	return storeScanPlaceDepth(place) >= 2 || !a.storeScanReturnsStruct(call)
}

// storeScanUnpacksLocal: value is a local that the source itself was put into, as in
// `some = Some.List(given)`. What a pattern takes out of it may be the whole source, while a
// pattern on the source only takes out parts of it.
func storeScanUnpacksLocal(value ast.Expr, header, params map[string]bool) bool {
	root := rootIdentExpr(storeScanUnwrap(value))
	return root != nil && header[root.Name] && !params[root.Name]
}
