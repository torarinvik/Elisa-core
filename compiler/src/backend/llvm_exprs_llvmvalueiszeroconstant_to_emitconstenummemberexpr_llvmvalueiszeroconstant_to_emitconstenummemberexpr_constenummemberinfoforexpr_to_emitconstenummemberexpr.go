//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
	"strings"
)

func (s *functionState) constEnumMemberInfoForExpr(expr ast.Expr) (*semantic.ConstEnumType, string, *semantic.ConstEnumMember, bool) {
	parts, ok := qualifiedFieldParts(expr)
	if !ok || len(parts) < 2 {
		return nil, "", nil, false
	}
	if canonical := s.resolvedPathRootName(expr); canonical != "" {
		parts = append(strings.Split(canonical, "."), parts[1:]...)
	}
	fullName := strings.Join(parts, ".")
	if !ok || fullName == "" {
		return nil, "", nil, false
	}
	var matchedType *semantic.ConstEnumType
	var matchedMemberName string
	for i := len(parts) - 1; i >= 1; i-- {
		baseName := strings.Join(parts[:i], ".")
		base, _, ok := s.lookupVisibleNamedType(baseName)
		if !ok {
			continue
		}
		constEnumType, ok := base.(*semantic.ConstEnumType)
		if !ok || constEnumType == nil {
			continue
		}
		memberName := strings.Join(parts[i:], ".")
		if matchedType == nil {
			matchedType = constEnumType
			matchedMemberName = memberName
		}
		if member, ok := constEnumType.Member(memberName); ok {
			return constEnumType, memberName, member, true
		}
	}
	if matchedType != nil {
		return matchedType, matchedMemberName, nil, true
	}
	return nil, "", nil, false
}
func (s *functionState) constEnumTypeForExpr(expr ast.Expr) (*semantic.ConstEnumType, bool) {
	if expr == nil {
		return nil, false
	}
	if constEnumType, ok := s.exprType(expr).(*semantic.ConstEnumType); ok {
		return constEnumType, true
	}
	switch n := expr.(type) {
	case *ast.Ident:
		base, _, ok := s.lookupVisibleNamedType(n.Name)
		if !ok {
			return nil, false
		}
		constEnumType, ok := base.(*semantic.ConstEnumType)
		return constEnumType, ok
	case *ast.FieldExpr:
		ident, ok := n.Object.(*ast.Ident)
		if !ok || n.Field != "Tag" {
			return nil, false
		}
		base, _, ok := s.lookupVisibleNamedType(ident.Name)
		if !ok {
			return nil, false
		}
		enumType, ok := base.(*semantic.EnumType)
		if !ok || !enumType.Packed || enumType.TagType == nil {
			return nil, false
		}
		return enumType.TagType, true
	case *ast.ParenExpr:
		return s.constEnumTypeForExpr(n.Inner)
	default:
		return nil, false
	}
}
func shorthandMemberNameBackend(expr *ast.ShorthandMemberExpr) string {
	if expr == nil {
		return ""
	}
	return strings.Join(expr.Parts, ".")
}
func shorthandMemberDisplayBackend(expr *ast.ShorthandMemberExpr) string {
	if expr == nil {
		return ".<invalid>"
	}
	return "." + shorthandMemberNameBackend(expr)
}
func (s *functionState) shorthandConstEnumMemberInfo(expr *ast.ShorthandMemberExpr) (*semantic.ConstEnumType, *semantic.ConstEnumMember, bool) {
	if expr == nil {
		return nil, nil, false
	}
	constEnumType, ok := s.exprType(expr).(*semantic.ConstEnumType)
	if !ok || constEnumType == nil {
		return nil, nil, false
	}
	member, ok := constEnumType.Member(shorthandMemberNameBackend(expr))
	if !ok || member == nil {
		return nil, nil, false
	}
	return constEnumType, member, true
}

func (s *functionState) emitConstEnumMemberExpr(constEnumType *semantic.ConstEnumType, member *semantic.ConstEnumMember) (llvm.ValueRef, semantic.Type, error) {
	if constEnumType == nil || member == nil {
		return nil, nil, fmt.Errorf("missing const enum member metadata")
	}
	llvmType, err := s.g.lowerType(constEnumType)
	if err != nil {
		return nil, nil, err
	}
	return llvm.ConstInt(llvmType, llvm.UnsignedLongLong(member.Value), boolToLLVMBool(member.Value < 0)), constEnumType, nil
}

// resolvedPathRootName is the declaration the analyzer resolved the bare root
// of a qualified path to, or "" when it recorded none.
func (s *functionState) resolvedPathRootName(expr ast.Expr) string {
	for {
		switch n := expr.(type) {
		case *ast.FieldExpr:
			expr = n.Object
		case *ast.ParenExpr:
			expr = n.Inner
		case *ast.Ident:
			if s == nil || s.g == nil || s.g.result == nil || !s.g.semanticReadView().HasOwnResolvedValueNamesMap() {
				return ""
			}
			canonical, _ := s.g.semanticReadView().LookupResolvedValueNames(n)
			return canonical
		default:
			return ""
		}
	}
}
