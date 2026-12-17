//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/regionframesyntax"
	"elisacore/src/semantic"
)

// A region with several growing containers gives each its own arena, a stack it can grow at the
// tail of (docs/71). All growth of a container must reach that one arena: a buffer that moves
// between arenas leaves holes, and a stack that only grows in place cannot take it back. The
// arena is therefore part of the variable's binding, where a reference declared from the
// container finds it, and a second variable of the same name does not. Which containers may
// have a stack that only grows in place follows from that (semantic containerReferencesIn).

// assignContainerStacks ties the arena stackTag(NAME) names, if any, to the declaration of each
// container at the top level of a region's body.
func (s *functionState) assignContainerStacks(body []ast.Stmt, stackTag func(name string) string) {
	for name, declaration := range regionframesyntax.RegionContainerDeclarations(body) {
		if tag := stackTag(name); tag != "" {
			s.assignContainerStack(declaration, tag)
		}
	}
}

func (s *functionState) assignContainerStack(declaration *ast.VarDeclStmt, tag string) {
	if declaration == nil {
		return
	}
	if s.containerStackTags == nil {
		s.containerStackTags = map[*ast.VarDeclStmt]string{}
	}
	s.containerStackTags[declaration] = tag
}

// emitContainerBuildingBlock emits a block that fills a container it declares and returns it. A
// container built for a variable with an arena of its own (currentDArraySinkTag) grows there from
// the start, as the variable does later.
func (s *functionState) emitContainerBuildingBlock(block *ast.ExprBlock, containerType semantic.Type) (llvm.ValueRef, semantic.Type, error) {
	tag := s.currentDArraySinkTag
	s.currentDArraySinkTag = ""
	if result, ok := block.Value.(*ast.Ident); ok && tag != "" {
		s.assignContainerStack(regionframesyntax.RegionContainerDeclarations(block.Stmts)[result.Name], tag)
	}
	return s.emitExprBlock(block, containerType)
}

// declaredStackTag names the arena that the container N declares, or refers to, grows in. It
// returns "" for the arena of the container's region. N itself must not be in scope yet.
func (s *functionState) declaredStackTag(n *ast.VarDeclStmt, declType semantic.Type) string {
	if tag, ok := s.containerStackTags[n]; ok {
		return tag
	}
	if _, isReference := declType.(*semantic.RefType); !isReference {
		return ""
	}
	source, _ := regionframesyntax.DeclaredReference(n)
	if source == nil {
		return ""
	}
	binding, _ := s.lookupBinding(source.Name)
	return binding.stackTag
}

// containerStackOwner returns the arena of its own that the container PLACE names grows in. PLACE
// is a variable, the address of one that a by-reference parameter takes, or a call of a method
// such as push that returns the container it is called on.
func (s *functionState) containerStackOwner(place ast.Expr) (treeAllocOwnerBinding, bool) {
	for {
		switch n := place.(type) {
		case *ast.ParenExpr:
			place = n.Inner
		case *ast.AddrOfExpr:
			place = n.Operand
		case *ast.CallExpr:
			method, ok := n.Func.(*ast.FieldExpr)
			if returnsReceiver, _ := semantic.BuiltinContainerMethod(s.exprType(n.Func)); !ok || !returnsReceiver {
				return treeAllocOwnerBinding{}, false
			}
			place = method.Object
		case *ast.Ident:
			binding, ok := s.lookupBinding(n.Name)
			if !ok {
				return treeAllocOwnerBinding{}, false
			}
			return s.regionArenaOwner(binding.stackTag)
		default:
			return treeAllocOwnerBinding{}, false
		}
	}
}

// darrayGrowthOwner resolves the arena a darray growth op (push/reserve/resize/...) allocates into:
// the container's own arena, or the one of its region, or the ambient one. All arenas of a region
// share one lifetime, so routing is layout-only and cannot affect when memory frees.
func (s *functionState) darrayGrowthOwner(opExpr, receiver ast.Expr, darrayType *semantic.DArrayType) (treeAllocOwnerBinding, bool) {
	if owner, ok := s.containerStackOwner(receiver); ok {
		return owner, true
	}
	if darrayType != nil {
		if owner, ok := s.regionArenaOwner(darrayType.Region); ok {
			return owner, true
		}
	}
	if owner, ok := s.lookupTreeAllocOwner(); ok {
		return owner, true
	}
	// Last resort: a growth op on a global-rooted container (the analyzer marked it
	// program-lifetime) allocates from the perm arena, with no ambient region needed.
	if owner, ok, err := s.permGrowthOwner(opExpr); err == nil && ok {
		return owner, true
	}
	return treeAllocOwnerBinding{}, false
}
