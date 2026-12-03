//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitBitGroupMemberExpr(expr *ast.FieldExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	groupType, ok := s.exprType(expr.Object).(*semantic.BitGroupType)
	if !ok || groupType == nil {
		return nil, nil, false, nil
	}
	member, ok := groupType.MemberMap[expr.Field]
	if !ok {
		return nil, nil, true, fmt.Errorf("%s has no packed member %s", groupType, expr.Field)
	}
	backing, _, err := s.emitExpr(expr.Object, groupType)
	if err != nil {
		return nil, nil, true, err
	}
	value, err := s.extractBitGroupMember(backing, groupType, member, expr.Field)
	return value, member.Type, true, err
}

func (s *functionState) emitBitGroupMemberAssign(target *ast.FieldExpr, valueExpr ast.Expr) (bool, error) {
	groupType, ok := s.exprType(target.Object).(*semantic.BitGroupType)
	if !ok || groupType == nil {
		return false, nil
	}
	member, ok := groupType.MemberMap[target.Field]
	if !ok {
		return true, fmt.Errorf("%s has no packed member %s", groupType, target.Field)
	}
	groupPtr, _, err := s.emitAddress(target.Object)
	if err != nil {
		return true, err
	}
	backingType := s.g.lowerBitInt(groupType.BackingWidth)
	current := llvm.BuildLoad2(s.builder, backingType, groupPtr, cStringFree(target.Field+".packed.cur"))
	value, _, err := s.emitExpr(valueExpr, member.Type)
	if err != nil {
		return true, err
	}
	updated, err := s.insertBitGroupMember(current, value, groupType, member, target.Field)
	if err != nil {
		return true, err
	}
	llvm.BuildStore(s.builder, updated, groupPtr)
	return true, nil
}

func (s *functionState) extractBitGroupMember(backing llvm.ValueRef, group *semantic.BitGroupType, member semantic.BitGroupMember, name string) (llvm.ValueRef, error) {
	backingType := s.g.lowerBitInt(group.BackingWidth)
	shifted := backing
	if member.Offset != 0 {
		shift := llvm.ConstInt(backingType, llvm.UnsignedLongLong(member.Offset), 0)
		shifted = llvm.BuildLShr(s.builder, backing, shift, cStringFree(name+".packed.shift"))
	}
	mask := llvm.ConstInt(backingType, llvm.UnsignedLongLong(semantic.BitWidthMaxUnsigned(member.Width)), 0)
	masked := llvm.BuildAnd(s.builder, shifted, mask, cStringFree(name+".packed.mask"))
	if group.Kind == semantic.BitGroupBitset {
		zero := llvm.ConstInt(backingType, 0, 0)
		return llvm.BuildICmp(s.builder, llvm.IntNE, masked, zero, cStringFree(name+".packed.test")), nil
	}
	memberLLVMType, err := s.g.lowerType(member.Type)
	if err != nil {
		return nil, err
	}
	return llvm.BuildTrunc(s.builder, masked, memberLLVMType, cStringFree(name+".packed.value")), nil
}

func (s *functionState) insertBitGroupMember(current llvm.ValueRef, value llvm.ValueRef, group *semantic.BitGroupType, member semantic.BitGroupMember, name string) (llvm.ValueRef, error) {
	backingType := s.g.lowerBitInt(group.BackingWidth)
	var widened llvm.ValueRef
	if group.Kind == semantic.BitGroupBitset {
		widened = llvm.BuildZExt(s.builder, value, backingType, cStringFree(name+".packed.bool"))
	} else {
		widened = llvm.BuildZExt(s.builder, value, backingType, cStringFree(name+".packed.extend"))
	}
	if member.Offset != 0 {
		shift := llvm.ConstInt(backingType, llvm.UnsignedLongLong(member.Offset), 0)
		widened = llvm.BuildShl(s.builder, widened, shift, cStringFree(name+".packed.place"))
	}
	memberMask := semantic.BitWidthMaxUnsigned(member.Width)
	maskBits := memberMask << member.Offset
	mask := llvm.ConstInt(backingType, llvm.UnsignedLongLong(maskBits), 0)
	clearMask := llvm.ConstNot(mask)
	cleared := llvm.BuildAnd(s.builder, current, clearMask, cStringFree(name+".packed.clear"))
	return llvm.BuildOr(s.builder, cleared, llvm.BuildAnd(s.builder, widened, mask, cStringFree(name+".packed.limit")), cStringFree(name+".packed.store")), nil
}
