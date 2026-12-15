package semantic

import (
	"elisacore/src/ast"
	"fmt"
	"strings"
)

// A fresh argument introduces a nominal, fieldless type at a specialization
// site. Reanalyzing the same syntax must recover the same identity, including
// in parallel workers. No mutable counter or runtime tag is required.
func (a *Analyzer) resolveSpecializationArgument(expr ast.TypeExpr, param ast.GenericParam) Type {
	n, ok := expr.(*ast.NamedType)
	if !ok || param.Kind != ast.GenericParamType || n.Name != "fresh" || n.Region != "" {
		return a.resolveGenericArgForParam(expr, param)
	}
	// Preserve existing programs which declared their own type called fresh.
	if _, ok := a.lookupTypeParamAt(n); ok {
		return a.resolveGenericArgForParam(expr, param)
	}
	if _, ok := a.lookupInterfaceAssocTypeAt(n); ok {
		return a.resolveGenericArgForParam(expr, param)
	}
	if _, _, ok := a.lookupVisibleType(n.Name); ok {
		return a.resolveGenericArgForParam(expr, param)
	}
	if param.InterfaceBound != "" {
		a.errorf(n.Pos(), "fresh identity cannot satisfy protocol bound %s", param.InterfaceBound)
		return invalidType
	}
	pos := n.Pos()
	name := fmt.Sprintf("$fresh@factory:%s:%d:%d:%d", pos.File, pos.Line, pos.Col, pos.Offset)
	decl := &ast.StructDecl{Position: pos, Name: name}
	identity := &StructType{Name: name, Decl: decl, Fields: map[string]Field{}}
	if a.contextualTypeBindings != nil {
		a.contextualTypeBindings[n] = identity
	}
	return identity
}

func isFreshIdentity(t *StructType) bool {
	return t != nil && strings.HasPrefix(t.Name, "$fresh@factory:")
}

// A factory template is shared by all aliases. Bind its pending owner
// leaves once per call, before argument checking and result substitution.
// Already instantiated identities passed through generic helpers are stable.
func bindFreshCallIdentities(result Type, call *ast.CallExpr, bindings map[string]Type) {
	visitIdentityLeaves(result, func(n *StructType) {
		if !isFreshIdentity(n) || bindings[n.Name] != nil {
			return
		}
		pos := call.Pos()
		name := fmt.Sprintf("$fresh@%s:%d:%d:%d/%s", pos.File, pos.Line, pos.Col, pos.Offset, n.Name)
		bindings[n.Name] = &StructType{Name: name, Decl: &ast.StructDecl{Position: pos, Name: name}, Fields: map[string]Field{}}
	})
}

// Walk type arguments, never nominal definitions (which can be recursive).
func visitIdentityLeaves(result Type, visit func(*StructType)) {
	switch n := result.(type) {
	case *StructType:
		visit(n)
	case *DArrayType:
		visitIdentityLeaves(n.Elem, visit)
	case *ViewType:
		visitIdentityLeaves(n.Elem, visit)
	case *DictType:
		visitIdentityLeaves(n.Key, visit)
		visitIdentityLeaves(n.Value, visit)
	case *SetType:
		visitIdentityLeaves(n.Elem, visit)
	case *GenericInstanceType:
		for _, arg := range n.Args {
			visitIdentityLeaves(arg, visit)
		}
	case *TupleType:
		for _, field := range n.Fields {
			visitIdentityLeaves(field.Type, visit)
		}
	case *OptionalType:
		visitIdentityLeaves(n.Value, visit)
	case *ErrorUnionType:
		visitIdentityLeaves(n.Value, visit)
	case *ArrayType:
		visitIdentityLeaves(n.Elem, visit)
	case *IDType:
		visitIdentityLeaves(n.Tag, visit)
	}
}

// A comprehension repeats its body but gives all elements one static type.
// An owner introduced outside may be shared. A new one cannot escape the body.
func (a *Analyzer) checkCollectedIdentity(expr *ast.ListComprehensionExpr, result Type) {
	start := expr.Pos()
	reported := false
	visitIdentityLeaves(result, func(n *StructType) {
		if reported || n == nil || n.Decl == nil || !strings.HasPrefix(n.Name, "$fresh@") || isFreshIdentity(n) {
			return
		}
		origin := n.Decl.Pos()
		if origin.File == start.File && origin.Offset >= start.Offset {
			// The source is evaluated once, even though its syntax follows
			// the projection. An iterator binding can forward its identity.
			fromSource := false
			visitIdentityLeaves(a.exprType(expr.Source), func(source *StructType) {
				if source != nil && source.Name == n.Name {
					fromSource = true
				}
			})
			if fromSource {
				return
			}
			a.errorf(start, "comprehension cannot collect an iteration-local fresh identity")
			reported = true
		}
	})
}
