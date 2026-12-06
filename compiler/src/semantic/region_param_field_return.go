package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/astscan"
)

// Returns tied to the implicit region of a reference parameter.
//
// A reference parameter without a region annotation (`m: mutable Mod&`) still points at
// storage in some caller region; call it `__rg_m`. Returning the parameter itself forwards
// the borrow and is checked at the call site. Returning something reached through a field
// of it (`m.bits[0:1]`, `m.items`) hides which region backs that field, so a region-less
// return type erases the tie and a caller can keep the result past the region's death:
//
//     def leak(m: mutable Mod&) -> view[u8]:          # rejected
//         return m.bits[0:1]
//     def ok[@r](m: mutable Mod& @r) -> view[u8] @r:  # accepted
//         return m.bits[0:1]
//
// The same holds for a container parameter that stores a borrow of another reference
// parameter (`holder.push(values)`) and is then returned.

// viewReturningMethods return a view into their receiver.
var viewReturningMethods = map[string]bool{"as_sview": true, "as_cstr": true, "as_view": true, "as_slice": true}

// borrowStoringMethods maps a container method to whether argument INDEX (of COUNT)
// is stored into the receiver.
func borrowStoringMethodStoresArgument(method string, index, count int) bool {
	switch method {
	case "push", "push_back", "push_front", "extend", "append", "append_many", "add":
		return index == 0
	case "insert", "set":
		return count > 0 && index+1 == count
	case "put", "get_or_insert":
		return true
	}
	return false
}

// returnTypeIsRegionKind reports whether a declared return type can carry a borrow.
func returnTypeIsRegionKind(t Type) bool {
	switch value := StripAggregateStateType(t).(type) {
	case *OptionalType:
		return value != nil && returnTypeIsRegionKind(value.Value)
	case *RefType, *ViewType, *SViewType, *CStrType, *DArrayType, *DictType, *SetType:
		return true
	}
	return false
}

// referenceParameterSymbol returns the parameter NAME resolves to when it is a typed
// reference parameter (not static, not an opaque `void&`).
func (a *Analyzer) referenceParameterSymbol(name string) (*Symbol, *RefType) {
	if a.currentScope == nil {
		return nil, nil
	}
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym == nil || sym.Kind != SymbolParam {
		return nil, nil
	}
	ref, isRef := sym.Type.(*RefType)
	// An `lmut` parameter is threaded by value, not borrowed with `&`.
	if !isRef || ref == nil || ref.Linear || ref.Storage == RefStorageStatic {
		return nil, nil
	}
	if builtin, isBuiltin := ref.Elem.(*BuiltinType); isBuiltin && builtin.Name == "void" {
		return nil, nil
	}
	return sym, ref
}

// declaredParameterRegion is the region a reference parameter is annotated with, or "".
func declaredParameterRegion(ref *RefType) string {
	if ref.Region != "" {
		return ref.Region
	}
	return containerRegion(ref.Elem)
}

// tiedReturnRoot returns the reference parameter a returned value borrows from. With
// includeDirect false the parameter itself does not count, only values reached
// through at least one struct-field hop.
func (a *Analyzer) tiedReturnRoot(expr ast.Expr, includeDirect bool) string {
	switch n := expr.(type) {
	case *ast.Ident:
		if includeDirect {
			if sym, _ := a.referenceParameterSymbol(n.Name); sym != nil {
				return n.Name
			}
		}
		return ""
	case *ast.FieldExpr:
		return a.derivedReturnBase(n.Object)
	case *ast.IndexExpr:
		// `recv.cast[T]` reinterprets the receiver: it forwards the borrow.
		if field, isField := n.Object.(*ast.FieldExpr); isField && field.Field == "cast" {
			return a.tiedReturnRoot(field.Object, includeDirect)
		}
		return a.fieldHoppedReturnBase(n.Object)
	case *ast.SliceExpr:
		return a.fieldHoppedReturnBase(n.Object)
	case *ast.AddrOfExpr:
		return a.tiedReturnRoot(n.Operand, includeDirect)
	case *ast.UnaryExpr:
		return a.tiedReturnRoot(n.Operand, includeDirect)
	case *ast.ParenExpr:
		return a.tiedReturnRoot(n.Inner, includeDirect)
	case *ast.CallExpr:
		if field, isField := n.Func.(*ast.FieldExpr); isField && viewReturningMethods[field.Field] {
			return a.tiedReturnRoot(field.Object, includeDirect)
		}
	}
	return ""
}

// derivedReturnBase follows field, index and slice hops down to a reference parameter.
func (a *Analyzer) derivedReturnBase(expr ast.Expr) string {
	switch n := expr.(type) {
	case *ast.Ident:
		if sym, _ := a.referenceParameterSymbol(n.Name); sym != nil {
			return n.Name
		}
	case *ast.FieldExpr:
		return a.derivedReturnBase(n.Object)
	case *ast.IndexExpr:
		return a.derivedReturnBase(n.Object)
	case *ast.SliceExpr:
		return a.derivedReturnBase(n.Object)
	case *ast.ParenExpr:
		return a.derivedReturnBase(n.Inner)
	case *ast.AddrOfExpr:
		return a.derivedReturnBase(n.Operand)
	case *ast.UnaryExpr:
		return a.derivedReturnBase(n.Operand)
	}
	return ""
}

// fieldHoppedReturnBase is derivedReturnBase for a base that must pass a field hop.
func (a *Analyzer) fieldHoppedReturnBase(expr ast.Expr) string {
	switch n := expr.(type) {
	case *ast.FieldExpr:
		return a.derivedReturnBase(n.Object)
	case *ast.ParenExpr:
		return a.fieldHoppedReturnBase(n.Inner)
	case *ast.IndexExpr:
		return a.fieldHoppedReturnBase(n.Object)
	case *ast.SliceExpr:
		return a.fieldHoppedReturnBase(n.Object)
	}
	return ""
}

// checkUnannotatedRefParamReturn reports a return tied to the implicit `__rg_<param>`
// region of a reference parameter when the declared return type does not carry it.
// It reports true when it rejected the return.
func (a *Analyzer) checkUnannotatedRefParamReturn(valueExpr ast.Expr, valueType Type, declaredReturnRegion string) bool {
	if a.currentFuncDecl == nil || !returnTypeIsRegionKind(a.currentReturn) || isRuntimeStdPermissionInternal(valueExpr.Pos().File) {
		return false
	}
	// A field whose own type names the declared return region keeps its tie.
	if region := containerRegion(valueType); region != "" && region == declaredReturnRegion {
		return false
	}
	if root := a.tiedReturnRoot(stripParenExpr(valueExpr), false); root != "" && borrowsReferentStorage(stripParenExpr(valueExpr)) {
		_, ref := a.referenceParameterSymbol(root)
		declared := declaredParameterRegion(ref)
		if declared == "" || declared != declaredReturnRegion {
			a.reportTiedReturn(valueExpr, root, declared)
			return true
		}
	}
	return a.checkStoredBorrowReturn(valueExpr, declaredReturnRegion)
}

// checkStoredBorrowReturn rejects returning a parameter container into which the body
// stores a borrow of a reference parameter whose region the return type does not carry.
func (a *Analyzer) checkStoredBorrowReturn(valueExpr ast.Expr, declaredReturnRegion string) bool {
	returned := rootIdentExpr(valueExpr)
	if returned == nil || a.currentScope == nil {
		return false
	}
	sym, ok := a.currentScope.Lookup(returned.Name)
	if !ok || sym == nil || sym.Kind != SymbolParam || !typeHasReferenceElement(sym.Type) {
		return false
	}
	reported := false
	astscan.WalkStatements(a.currentFuncDecl.Body, func(node any) {
		call, isCall := node.(*ast.CallExpr)
		if reported || !isCall || call == nil {
			return
		}
		method, isMethod := call.Func.(*ast.FieldExpr)
		if !isMethod || method == nil {
			return
		}
		if receiver := rootIdentExpr(method.Object); receiver == nil || receiver.Name != returned.Name {
			return
		}
		for index, argument := range call.Args {
			if !borrowStoringMethodStoresArgument(method.Field, index, len(call.Args)) {
				continue
			}
			source := a.tiedReturnRoot(stripParenExpr(argument), true)
			if source == "" {
				continue
			}
			_, ref := a.referenceParameterSymbol(source)
			if declared := declaredParameterRegion(ref); declared == "" || declared != declaredReturnRegion {
				a.reportTiedReturn(valueExpr, returned.Name, declared)
				reported = true
				return
			}
		}
	}, map[uintptr]bool{})
	return reported
}

// borrowsReferentStorage reports a returned expression that takes a fresh borrow of the
// storage it reaches (a slice, an address, a receiver view). Reading a view or reference
// that is stored in a field (`return m.owner`) returns what the caller stored there, which
// the call site already tracks as the argument's contents.
func borrowsReferentStorage(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.SliceExpr, *ast.AddrOfExpr:
		return true
	case *ast.CallExpr:
		field, isField := n.Func.(*ast.FieldExpr)
		return isField && viewReturningMethods[field.Field]
	}
	return false
}

// typeHasReferenceElement reports whether a container's elements can hold a reference.
func typeHasReferenceElement(t Type) bool {
	switch value := StripAggregateStateType(stripRefForBounds(t)).(type) {
	case *DArrayType:
		return value != nil && typeContainsReference(value.Elem)
	case *DictType:
		return value != nil && (typeContainsReference(value.Key) || typeContainsReference(value.Value))
	case *SetType:
		return value != nil && typeContainsReference(value.Elem)
	}
	return false
}

func typeContainsReference(t Type) bool {
	switch value := StripAggregateStateType(t).(type) {
	case *RefType:
		return true
	case *OptionalType:
		return value != nil && typeContainsReference(value.Value)
	case *DArrayType, *DictType, *SetType:
		return typeHasReferenceElement(value)
	}
	return false
}

// reportTiedReturn names the declared region of ROOT, or its implicit `__rg_` region.
func (a *Analyzer) reportTiedReturn(valueExpr ast.Expr, root, declared string) {
	region := declared
	if region == "" {
		region = "__rg_" + root
	}
	a.errorf(valueExpr.Pos(), "value tied to region parameter %q cannot be returned with a region-less type (its lifetime is the caller's %q region); annotate the return type with `@%s` (e.g. `-> view[u8] @%s`) so the borrow stays tied to the caller's region", region, region, region, region)
}
