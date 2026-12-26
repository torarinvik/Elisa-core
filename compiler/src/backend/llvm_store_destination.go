//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/semantic"
)

// enterStoreDestination makes the region that a reference parameter names for target the
// allocation owner while value, which writes out storage, is built, and returns the call that
// restores the previous owner. The analyzer checked the store under the same choice.
func (s *functionState) enterStoreDestination(target, value ast.Expr) func() {
	root := semantic.PlaceRoot(target)
	isConstructor := func(call *ast.CallExpr) bool {
		_, _, ok := s.enumConstructorInfo(call)
		return ok
	}
	if root == nil || s.fnType == nil || !semantic.BuildsStorage(value, isConstructor) {
		return func() {}
	}
	binding, ok := s.lookupBinding(root.Name)
	if !ok {
		return func() {}
	}
	owner, ok := s.regionArenaOwner(semantic.ReferredRegion(binding.typ, s.fnType.RegionParams))
	if !ok {
		return func() {}
	}
	saved := s.treeAllocOwner
	s.treeAllocOwner = owner
	return func() { s.treeAllocOwner = saved }
}
