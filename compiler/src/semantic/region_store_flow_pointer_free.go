package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// Which places, values and elements hold no pointer, as far as the declarations say. An assignment
// between them moves no storage, so the walk links nothing for it.

// storeFlowPointerFreePlace reports an assignment place whose resolved value cannot
// contain Elisa region storage. A write to such a field/index may mutate its owning
// aggregate, but it cannot store a borrow there.
func (a *Analyzer) storeFlowPointerFreePlace(expr ast.Expr) bool {
	typ := a.storeFlowExprType(expr)
	if typ == nil {
		typ = a.storeFlowPlaceType(expr)
	}
	if typ != nil {
		return storeFlowPointerFreeReturn(typ, map[Type]bool{})
	}
	// During summary convergence, assignment targets are visited before their
	// index-base expression has necessarily been type-checked. Recover the
	// element type from every same-named typed binder rather than treating a
	// cold `values: darray[u32]` base as unknown and linking its scalar store to
	// every name in the assignment. Shadowing and untyped/generic bindings fail
	// closed below.
	index, ok := returnBorrowStripParens(expr).(*ast.IndexExpr)
	return ok && a.storeFlowPointerFreeIndexedElement(index.Object)
}

// storeFlowPointerFreeValue is storeFlowPointerFreePlace, plus the length of a certain builtin
// darray (`xs.count`) or sequence (`rows.len`), whose type is known even before the chain is
// type-checked.
func (a *Analyzer) storeFlowPointerFreeValue(expr ast.Expr) bool {
	if fe, ok := returnBorrowStripParens(expr).(*ast.FieldExpr); ok && fe != nil {
		if fe.Field == "count" && a.storeFlowDarrayPlace(fe.Object) || fe.Field == "len" && a.storeFlowLengthPlace(fe.Object) {
			return true
		}
	}
	return a.storeFlowPointerFreePlace(expr)
}

// storeFlowLengthPlace reports that a place is a builtin sequence whose `len` is an integer:
// a view, sview, fixed array or darray, by its type or by every typed binding of its name.
func (a *Analyzer) storeFlowLengthPlace(expr ast.Expr) bool {
	t := a.storeFlowPlaceType(expr)
	if ref, ok := t.(*RefType); ok && ref != nil {
		t = ref.Elem
	}
	switch t.(type) {
	case *ViewType, *SViewType, *ArrayType, *DArrayType:
		return true
	}
	id, ok := returnBorrowStripParens(expr).(*ast.Ident)
	if !ok || id == nil || a.storeFlowCurrentDecl == nil {
		return false
	}
	bindings := a.storeFlowBinderIndexFor(a.storeFlowCurrentDecl).typedBindings(id.Name)
	for _, binding := range bindings {
		if !storeFlowSequenceTypeExpr(binding.t) {
			return false
		}
	}
	return len(bindings) != 0
}

// storeFlowSequenceTypeExpr reports a declared view, sview, fixed array or darray type.
func storeFlowSequenceTypeExpr(t ast.TypeExpr) bool {
	for t != nil {
		switch tt := t.(type) {
		case *ast.MutableType:
			t = tt.Elem
		case *ast.RefType:
			t = tt.Elem
		case *ast.ArrayType:
			return true
		case *ast.BuiltinTypeExpr:
			return tt.Name == "view" || tt.Name == "sview" || tt.Name == "darray"
		default:
			return false
		}
	}
	return false
}

func (a *Analyzer) storeFlowPointerFreeIndexedElement(base ast.Expr) bool {
	base = returnBorrowStripParens(base)
	id, ok := base.(*ast.Ident)
	if !ok || id == nil || id.Name == "" || a.storeFlowCurrentDecl == nil {
		return false
	}
	idx := a.storeFlowBinderIndexFor(a.storeFlowCurrentDecl)
	if idx.untyped[id.Name] {
		return false
	}
	if idx.hasRangeName(id.Name) {
		return false
	}
	found := false
	for _, binder := range idx.typedBindings(id.Name) {
		elem, isDarray := storeFlowDarrayElementTypeExpr(binder.t)
		if !isDarray || !a.storeFlowPointerFreeTypeExpr(elem, map[Type]bool{}) {
			return false
		}
		found = true
	}
	return found
}

func storeFlowDarrayElementTypeExpr(t ast.TypeExpr) (ast.TypeExpr, bool) {
	for t != nil {
		switch tt := t.(type) {
		case *ast.MutableType:
			if tt == nil {
				return nil, false
			}
			t = tt.Elem
		case *ast.RefType:
			if tt == nil {
				return nil, false
			}
			t = tt.Elem
		case *ast.BuiltinTypeExpr:
			if tt != nil && tt.Name == "darray" && len(tt.TypeArgs) == 1 && len(tt.ValueArgs) == 0 {
				return tt.TypeArgs[0], true
			}
			return nil, false
		default:
			return nil, false
		}
	}
	return nil, false
}

// storeFlowPointerFreeAccessRoots counts roots named only by pointer-free field or
// index reads. Those reads produce scalar/POD values and must not make their aggregate
// appear to exchange a borrow with another expression in the same assignment.
func (a *Analyzer) storeFlowPointerFreeAccessRoots(expr ast.Expr) map[string]int {
	roots := map[string]int{}
	var walk func(reflect.Value)
	walk = func(value reflect.Value) {
		if !value.IsValid() {
			return
		}
		switch value.Kind() {
		case reflect.Interface:
			if !value.IsNil() {
				walk(value.Elem())
			}
		case reflect.Pointer:
			if value.IsNil() || !value.CanInterface() {
				return
			}
			var place ast.Expr
			switch node := value.Interface().(type) {
			case *ast.FieldExpr:
				place = node
			case *ast.IndexExpr:
				place = node
			}
			if place != nil && a.storeFlowPointerFreePlace(place) {
				if names, ok := storeFlowChainRoots(place); ok {
					for _, name := range names {
						roots[name]++
					}
					return
				}
			}
			walk(value.Elem())
		case reflect.Struct:
			for _, index := range storeFlowTypeInfoOf(value.Type()).fields {
				walk(value.Field(index))
			}
		case reflect.Slice, reflect.Array:
			for index := 0; index < value.Len(); index++ {
				walk(value.Index(index))
			}
		}
	}
	walk(reflect.ValueOf(expr))
	return roots
}
