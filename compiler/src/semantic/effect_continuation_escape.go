package semantic

import (
	"reflect"
	"slices"
	"strings"

	"elisacore/src/ast"
)

// A continuation keeps what its computation was given until it is resumed or cancelled.
// Being linear, it can outlive its installation only through the answer, through storage
// a capture reaches, or through a global. Where one of those can hold a continuation,
// nothing it keeps may be borrowed.

// checkedInstallation is what is checked of an installation once drop types are known.
type checkedInstallation struct {
	handler  *EffectHandler
	captures []Type
}

func (a *Analyzer) checkResumableInstallations() {
	for _, installation := range a.installations {
		for i, capture := range installation.captures {
			if a.containsTrackedProtocolCarrierValues(capture, map[string]bool{}) || DropHookSymbol(capture) != "" {
				a.errorf(installation.handler.Decl.HandlerParams[i].Position, "resumable handler %q captures a value that can be used only once, and each of its operations takes the captures again; capture a value that can be copied", installation.handler.Decl.HandlerName)
			}
		}
	}
}

// mayEscape reports whether a continuation of the installation can outlive it.
func (g *resumableGenerator) mayEscape(captures []Type, answer Type) bool {
	a := g.analyzer
	return handlerWritesGlobals(g.installation.handler) || a.holds(answer, heldContinuation) ||
		slices.ContainsFunc(captures, func(capture Type) bool { return a.holds(capture, heldContinuation) })
}

// refuseEscapingValues looks at what a continuation that can outlive its installation
// keeps: the captures, the helper's arguments and what the operations exchange. None may
// borrow. The captures may not own storage either, since nothing copies them.
func (g *resumableGenerator) refuseEscapingValues(captures []Type, held []ast.ParamDecl) {
	a, handler := g.analyzer, g.installation.handler
	refuseCapture := func(i int, reason string) {
		if g.plan.refusedCaptures == nil {
			g.plan.refusedCaptures = map[*EffectHandler]bool{}
		}
		if !g.plan.refusedCaptures[handler] {
			g.plan.refusedCaptures[handler] = true
			a.errorf(handler.Decl.HandlerParams[i].Position, reason, handler.Decl.HandlerName)
		}
	}
	for i, capture := range captures {
		if a.holds(capture, heldBorrow) {
			refuseCapture(i, "resumable handler %q captures a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; capture values only")
		} else if a.holds(capture, heldStorage) {
			refuseCapture(i, "resumable handler %q captures a value that owns storage, such as an array, and its continuation can outlive the installation and that storage through its answer, a capture or a global; pass the value to the helper or send it with an operation, which copy it")
		}
	}
	var refused []string
	for _, value := range held {
		if a.holds(a.resolveType(value.Type), heldBorrow) && !slices.Contains(refused, value.Name) {
			refused = append(refused, value.Name)
			a.errorf(g.installation.position, "%q in this resumable installation is or holds a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; pass values only", value.Name)
		}
	}
}

// handlerWritesGlobals reports a clause that is granted, or grants itself, `Global`.
func handlerWritesGlobals(handler *EffectHandler) bool {
	found := false
	names := func(refs []ast.PermissionRef) {
		for _, ref := range refs {
			found = found || ref.Name == "Global"
		}
	}
	for _, member := range handler.Decl.Members {
		walkSyntax(reflect.ValueOf(member), func(node any) {
			switch n := node.(type) {
			case *ast.FuncDecl:
				names(n.Permissions)
			case *ast.CanStmt:
				names(n.Permissions)
			case *ast.CanExpr:
				names(n.Permissions)
			}
		})
	}
	return found
}

// heldValue is what typeReaches looks for in a type.
type heldValue int

const (
	heldContinuation   heldValue = iota // an `Effects::Resume`
	heldBorrow                          // a reference, a view or a string view
	heldWritableBorrow                  // a reference or a view that is written through
	heldStorage                         // a container of its own
	heldUncopied                        // a container of its own that `clone` has no copy of
)

// holds reports whether a value of typ is or can hold a wanted one.
func (a *Analyzer) holds(typ Type, wanted heldValue) bool {
	return a.typeReaches(typ, wanted, map[string]bool{})
}

// typeReaches is holds for a part of a type. visited keeps the search of a recursive type
// finite.
func (a *Analyzer) typeReaches(typ Type, wanted heldValue, visited map[string]bool) bool {
	if typ == nil || visited[typ.String()] {
		return false
	}
	visited[typ.String()] = true
	any := func(types ...Type) bool {
		return slices.ContainsFunc(types, func(typ Type) bool { return a.typeReaches(typ, wanted, visited) })
	}
	switch n := typ.(type) {
	case *AggregateStateType:
		return any(n.Base)
	case *GenericInstanceType, *StructType:
		if a.isContinuationType(typ) {
			return wanted == heldContinuation
		}
		for _, field := range a.storedFields(typ) {
			if any(field) {
				return true
			}
		}
		return false
	case *EnumType:
		if wanted == heldUncopied {
			return a.holds(typ, heldStorage)
		}
		return slices.ContainsFunc(n.Variants, func(variant *EnumVariant) bool { return any(variant.Payload...) })
	case *TupleType:
		return slices.ContainsFunc(n.Fields, func(field TupleField) bool { return any(field.Type) })
	case *OptionalType:
		return any(n.Value)
	case *ErrorUnionType:
		return any(n.Value)
	case *RefType:
		return a.borrowReaches(n.Mutable, n.Elem, wanted, visited)
	case *ViewType:
		return a.borrowReaches(n.Mutable, n.Elem, wanted, visited)
	case *SViewType:
		return wanted == heldBorrow
	case *ArrayType:
		return any(n.Elem)
	case *DArrayType:
		return wanted == heldStorage || any(n.Elem)
	case *DictType:
		return wanted == heldStorage || wanted == heldUncopied || any(n.Key, n.Value)
	case *SetType:
		return wanted == heldStorage || wanted == heldUncopied || any(n.Elem)
	}
	return false
}

// borrowReaches is typeReaches for a reference to, or a view of, elem.
func (a *Analyzer) borrowReaches(mutable bool, elem Type, wanted heldValue, visited map[string]bool) bool {
	switch wanted {
	case heldBorrow:
		return true
	case heldWritableBorrow:
		return mutable || a.typeReaches(elem, wanted, visited)
	default:
		return wanted == heldContinuation && a.typeReaches(elem, wanted, visited)
	}
}

func (a *Analyzer) isContinuationType(typ Type) bool {
	if instance, ok := typ.(*GenericInstanceType); ok {
		typ = instance.Base
	}
	base, ok := typ.(*StructType)
	return ok && (base.Name == "Effects.Resume" || strings.HasSuffix(base.Name, ".Effects.Resume"))
}
