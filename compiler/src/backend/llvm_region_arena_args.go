//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"strings"
)

func regionTypeArgumentName(t semantic.Type) string {
	switch region := t.(type) {
	case *semantic.RegionParamType:
		if region != nil {
			return region.Name
		}
	case *semantic.RegionValueType:
		if region != nil {
			return region.Name
		}
	}
	return ""
}

// matchedRegionName finds the actual region paired with a callee region parameter
// in corresponding formal and argument types. It covers both container regions
// and nominal region-generic values, including opaque/phantom wrappers such as a
// JSON handle whose backing lifetime exists only in its type argument.
func matchedRegionName(formal, actual semantic.Type, regionParam string) string {
	if formal == nil || actual == nil || regionParam == "" {
		return ""
	}
	formal = semantic.StripAggregateStateType(formal)
	actual = semantic.StripAggregateStateType(actual)
	switch f := formal.(type) {
	case *semantic.RegionParamType:
		if f.Name == regionParam {
			return regionTypeArgumentName(actual)
		}
	case *semantic.RefType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.RefType); ok && a.Region != "" {
				return a.Region
			}
		}
		if a, ok := actual.(*semantic.RefType); ok {
			return matchedRegionName(f.Elem, a.Elem, regionParam)
		}
	case *semantic.DArrayType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.DArrayType); ok {
				return a.Region
			}
		}
		if a, ok := actual.(*semantic.DArrayType); ok {
			return matchedRegionName(f.Elem, a.Elem, regionParam)
		}
	case *semantic.DictType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.DictType); ok {
				return a.Region
			}
		}
		if a, ok := actual.(*semantic.DictType); ok {
			if name := matchedRegionName(f.Key, a.Key, regionParam); name != "" {
				return name
			}
			return matchedRegionName(f.Value, a.Value, regionParam)
		}
	case *semantic.SetType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.SetType); ok {
				return a.Region
			}
		}
		if a, ok := actual.(*semantic.SetType); ok {
			return matchedRegionName(f.Elem, a.Elem, regionParam)
		}
	case *semantic.ViewType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.ViewType); ok {
				return a.Region
			}
		}
		if a, ok := actual.(*semantic.ViewType); ok {
			return matchedRegionName(f.Elem, a.Elem, regionParam)
		}
	case *semantic.SViewType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.SViewType); ok {
				return a.Region
			}
		}
	case *semantic.CStrType:
		if f.Region == regionParam {
			if a, ok := actual.(*semantic.CStrType); ok {
				return a.Region
			}
		}
	case *semantic.GenericInstanceType:
		a, ok := actual.(*semantic.GenericInstanceType)
		if !ok || f.Name != a.Name || len(f.Args) != len(a.Args) {
			return ""
		}
		if base, ok := f.Base.(*semantic.StructType); ok {
			for index, param := range structGenericParams(base) {
				if index >= len(f.Args) || index >= len(a.Args) || param.Kind != ast.GenericParamRegion {
					continue
				}
				if regionTypeArgumentName(f.Args[index]) == regionParam {
					if name := regionTypeArgumentName(a.Args[index]); name != "" {
						return name
					}
				}
			}
		}
		for index := range f.Args {
			if name := matchedRegionName(f.Args[index], a.Args[index], regionParam); name != "" {
				return name
			}
		}
	case *semantic.OptionalType:
		if a, ok := actual.(*semantic.OptionalType); ok {
			return matchedRegionName(f.Value, a.Value, regionParam)
		}
	case *semantic.ErrorUnionType:
		if a, ok := actual.(*semantic.ErrorUnionType); ok {
			return matchedRegionName(f.Value, a.Value, regionParam)
		}
	case *semantic.ArrayType:
		if a, ok := actual.(*semantic.ArrayType); ok {
			return matchedRegionName(f.Elem, a.Elem, regionParam)
		}
	case *semantic.TupleType:
		if a, ok := actual.(*semantic.TupleType); ok && len(f.Fields) == len(a.Fields) {
			for index := range f.Fields {
				if name := matchedRegionName(f.Fields[index].Type, a.Fields[index].Type, regionParam); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

func (s *functionState) regionArenaPointer(region string) llvm.ValueRef {
	if s == nil || region == "" {
		return nil
	}
	region = substituteRegionName(region, s.typeMap)
	if owner, ok := s.regionArenaOwner(region); ok {
		if arena, err := s.treeOwnerArenaRefValue(owner, region); err == nil && arena != nil {
			return arena
		}
	}
	if binding, ok := s.lookupBinding(region); ok && semantic.IsArenaValueOrRefType(binding.typ) {
		if ref, isRef := binding.typ.(*semantic.RefType); isRef && ref != nil && semantic.IsArenaValueOrRefType(ref.Elem) {
			ptrType := llvm.PointerTypeInContext(s.g.context, 0)
			return llvm.BuildLoad2(s.builder, ptrType, binding.ptr, cStringFree("region.arena."+region))
		}
		return binding.ptr
	}
	return nil
}

// placeRegionArena returns the address of the region a place region names, `holder.memory`:
// an `owned region` field reached from a local or parameter through fields, following each
// reference on the way. It returns nil for a region name that is not such a place.
func (s *functionState) placeRegionArena(region string) llvm.ValueRef {
	path := strings.Split(region, ".")
	if len(path) < 2 {
		return nil
	}
	binding, ok := s.lookupBinding(path[0])
	if !ok {
		return nil
	}
	address, typ := binding.ptr, binding.typ
	for _, field := range path[1:] {
		fieldType, index, containerType, pointerLike, err := s.g.fieldInfo(typ, field)
		if err != nil {
			return nil
		}
		if pointerLike {
			address = llvm.BuildLoad2(s.builder, llvm.PointerTypeInContext(s.g.context, 0), address, cStringFree("region.place.base"))
		}
		layout, err := s.g.lowerType(containerType)
		if err != nil {
			return nil
		}
		address = llvm.BuildStructGEP2(s.builder, layout, address, llvm.Unsigned(index), cStringFree("region.place."+field))
		typ = fieldType
	}
	if !semantic.IsArenaValueOrRefType(typ) {
		return nil
	}
	return address
}
