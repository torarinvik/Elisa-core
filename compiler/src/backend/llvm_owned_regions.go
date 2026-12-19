//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// regionFieldsLast moves a struct literal's `owned region` fields to the end of its
// evaluation order. Moving a region into the holder empties the local, so every field that
// is built in that region must be built first.
func regionFieldsLast(structType semantic.Type, fields []structLiteralField, order []int) []int {
	base := semantic.StructBase(structType)
	if base == nil || base.RegionTies == nil {
		return order
	}
	reordered := make([]int, 0, len(order))
	var regions []int
	for _, index := range order {
		if index < len(fields) && ast.IsOwnedRegionType(fields[index].Decl.Type) {
			regions = append(regions, index)
			continue
		}
		reordered = append(reordered, index)
	}
	return append(reordered, regions...)
}

// emitStructLitFieldValue emits one struct literal argument. A field tied to a sibling owned
// region is built in the local region the literal moves into that sibling.
func (s *functionState) emitStructLitFieldValue(expr *ast.StructLitExpr, structType semantic.Type, field structLiteralField, arg ast.Expr) (llvm.ValueRef, error) {
	region := semantic.TiedFieldAllocationRegion(semantic.StructBase(structType), expr, field.Decl.Name)
	if region == "" {
		value, _, err := s.emitExpr(arg, field.Type)
		return value, err
	}
	owner, ok := s.regionArenaOwner(region)
	if !ok {
		value, _, err := s.emitExpr(arg, field.Type)
		return value, err
	}
	saved, savedTied := s.treeAllocOwner, s.buildingTiedField
	s.treeAllocOwner, s.buildingTiedField = owner, true
	s.treeAllocOwner.storeAnchorBlock, s.treeAllocOwner.storeAnchorInstr = s.captureStoreAnchor()
	defer func() { s.treeAllocOwner, s.buildingTiedField = saved, savedTied }()
	value, _, err := s.emitExpr(arg, field.Type)
	return value, err
}
