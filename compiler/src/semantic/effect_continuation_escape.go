package semantic

import (
	"reflect"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A continuation keeps what its computation was given until it is resumed or cancelled.
// Being linear, it can outlive its installation only through the answer, through storage
// a capture reaches, or through a global. Where one of those can hold a continuation,
// nothing it keeps may be borrowed.

// checkedInstallation is what is checked of an installation once drop types and regions
// are known.
type checkedInstallation struct {
	handler  *EffectHandler
	root     *ast.FuncDecl
	captures []Type
	escapes  bool
	position lexer.Pos
}

func (a *Analyzer) checkResumableInstallations() {
	for _, installation := range a.installations {
		name := installation.handler.Decl.HandlerName
		if installation.escapes && functionTypeIsRegionPolymorphic(a.funcTypeForRegionPoly(installation.root)) {
			a.errorf(installation.position, "resumable handler %q answers a value allocated in the region of its installation, and its continuation can outlive the installation through its answer, a capture or a global; answer a value that owns no region storage", name)
		}
		for i, capture := range installation.captures {
			if a.containsTrackedProtocolCarrierValues(capture, map[string]bool{}) || DropHookSymbol(capture) != "" {
				a.errorf(installation.handler.Decl.HandlerParams[i].Position, "resumable handler %q captures a value that can be used only once, and each of its operations takes the captures again; capture a value that can be copied", name)
			}
		}
	}
}

// refuseEscapingBorrows looks at an installation's captures and at what else its
// continuation holds: the helper's arguments and what its operations send.
func (g *resumableGenerator) refuseEscapingBorrows(captures, held []ast.ParamDecl, answer ast.TypeExpr, root *ast.FuncDecl) {
	a, handler := g.analyzer, g.installation.handler
	holds := func(typ ast.TypeExpr, wanted heldValue) bool {
		return typeReaches(a.resolveType(typ), wanted, map[Type]bool{})
	}
	checked := checkedInstallation{handler: handler, root: root, position: g.installation.position}
	checked.escapes = handlerWritesGlobals(handler) || holds(answer, heldContinuation)
	for _, capture := range captures {
		checked.captures = append(checked.captures, a.resolveType(capture.Type))
		checked.escapes = checked.escapes || holds(capture.Type, heldContinuation)
	}
	a.installations = append(a.installations, checked)
	if !checked.escapes {
		return
	}
	for i, capture := range captures {
		if holds(capture.Type, heldBorrow) && !g.plan.refusedCaptures[handler] {
			if g.plan.refusedCaptures == nil {
				g.plan.refusedCaptures = map[*EffectHandler]bool{}
			}
			g.plan.refusedCaptures[handler] = true
			a.errorf(handler.Decl.HandlerParams[i].Position, "resumable handler %q captures a reference or view, and its continuation can outlive the installation through its answer, a capture or a global; capture values only", handler.Decl.HandlerName)
		}
	}
	var refused []string
	for _, value := range held {
		if holds(value.Type, heldBorrow) && !slices.Contains(refused, value.Name) {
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
	heldContinuation heldValue = iota // an `Effects::Resume`
	heldBorrow                        // a reference, a view or a string view
)

// typeReaches reports whether a value of typ is or can hold a wanted one. visited keeps
// the search of a recursive type finite.
func typeReaches(typ Type, wanted heldValue, visited map[Type]bool) bool {
	if typ == nil || visited[typ] {
		return false
	}
	visited[typ] = true
	any := func(types ...Type) bool {
		return slices.ContainsFunc(types, func(typ Type) bool { return typeReaches(typ, wanted, visited) })
	}
	switch n := typ.(type) {
	case *GenericInstanceType:
		return any(n.Args...) || any(n.Base)
	case *StructType:
		if n.Name == "Effects.Resume" || strings.HasSuffix(n.Name, ".Effects.Resume") {
			return wanted == heldContinuation
		}
		for _, field := range n.Fields {
			if any(field.Type) {
				return true
			}
		}
		return false
	case *EnumType:
		return slices.ContainsFunc(n.Variants, func(variant *EnumVariant) bool { return any(variant.Payload...) })
	case *TupleType:
		return slices.ContainsFunc(n.Fields, func(field TupleField) bool { return any(field.Type) })
	case *OptionalType:
		return any(n.Value)
	case *ErrorUnionType:
		return any(n.Value)
	case *RefType:
		return wanted == heldBorrow || any(n.Elem)
	case *ViewType:
		return wanted == heldBorrow || any(n.Elem)
	case *SViewType:
		return wanted == heldBorrow
	case *ArrayType:
		return any(n.Elem)
	case *DArrayType:
		return any(n.Elem)
	case *DictType:
		return any(n.Key, n.Value)
	case *SetType:
		return any(n.Elem)
	}
	return false
}
