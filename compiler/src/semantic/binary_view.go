package semantic

import "elisacore/src/ast"

// BinaryValueSize counts only initialized payload bytes. The target must
// independently agree on the stride before exposing this storage as bytes.
func BinaryValueSize(t Type) (int, bool) {
	// Fixed arrays are eligible as inline fields of a record.
	if _, array := t.(*ArrayType); array {
		return 0, false
	}
	return binaryValueSize(t, make(map[*StructType]bool))
}

func binaryValueSize(t Type, active map[*StructType]bool) (int, bool) {
	switch v := t.(type) {
	case *BuiltinType:
		switch v.Name {
		case "i8", "u8", "i16", "u16", "i32", "u32", "i64", "u64", "f16", "f32", "f64":
			layout, ok := hostABIBuiltinLayout(v.Name)
			return layout.Size, ok
		}
	case *ArrayType:
		// An inline array repeats the element stride. Reject unsized and
		// zero-length fields, and check the product before computing it.
		if !v.HasConstSize || v.ConstSize <= 0 {
			return 0, false
		}
		width, ok := binaryValueSize(v.Elem, active)
		if !ok || width <= 0 || v.ConstSize > int64(^uint(0)>>1)/int64(width) {
			return 0, false
		}
		return int(v.ConstSize) * width, true
	case *StructType:
		if v.Decl == nil || active[v] || !annotationsHave(v.Decl.Annotations, "fixed_layout") ||
			v.Affine || v.Resource || v.Store || v.HasTypestate || v.HasPackedGroups || v.PackedLayout ||
			v.CBindHeader != "" || v.Dynamic != nil || len(v.GenericParams) != 0 || len(v.Invariants) != 0 ||
			len(v.Fields) != len(v.Decl.Fields) {
			return 0, false
		}
		active[v] = true
		defer delete(active, v)
		size := 0
		for _, decl := range v.Decl.Fields {
			field := v.Fields[decl.Name]
			if decl.Private || field.IsTail || field.Ghost || field.Phantom {
				return 0, false
			}
			width, ok := binaryValueSize(field.Type, active)
			if !ok || width > int(^uint(0)>>1)-size {
				return 0, false
			}
			size += width
		}
		return size, size > 0
	}
	return 0, false
}

func (a *Analyzer) analyzeBinaryBytes(call *ast.CallExpr) Type {
	if len(call.Args) != 1 || call.NamedArgCount() != 0 || call.HasArgForward {
		a.errorf(call.Pos(), "binary_bytes expects one positional view argument")
		return invalidType
	}
	source, ok := denseDViewType(a.analyzeExpr(call.Args[0]))
	if !ok {
		a.errorf(call.Pos(), "binary_bytes requires a dense view")
		return invalidType
	}
	if !a.checkBinaryLayout(call, "binary_bytes", source.Elem) {
		return invalidType
	}
	return &ViewType{Elem: a.namedTypes["u8"], SurfaceName: "view", Region: source.Region}
}

func (a *Analyzer) checkBinaryLayout(call *ast.CallExpr, name string, elem Type) bool {
	width, safe := BinaryValueSize(elem)
	if !safe {
		a.errorf(call.Pos(), "%s requires fixed-width numbers or a public, padding-free @fixed_layout record, got %s", name, elem)
		return false
	}
	layout, known := a.hostABILayoutForType(elem, make(map[string]bool))
	if !known || layout.Size != width {
		a.errorf(call.Pos(), "%s cannot expose padding in %s", name, elem)
		return false
	}
	return true
}

// Reading a value from bytes is stricter than observing its representation:
// a refinement erased to its base type may exclude some bit patterns.
func binaryTargetMatches(expr ast.TypeExpr, target Type) bool {
	if array, ok := target.(*ArrayType); ok {
		decl, explicit := expr.(*ast.ArrayType)
		return explicit && binaryTargetMatches(decl.Elem, array.Elem)
	}
	named, ok := expr.(*ast.NamedType)
	if !ok || named.Region != "" || named.Name != target.String() {
		return false
	}
	if record, ok := target.(*StructType); ok {
		for _, field := range record.Decl.Fields {
			if !binaryTargetMatches(field.Type, record.Fields[field.Name].Type) {
				return false
			}
		}
	}
	return true
}

func (a *Analyzer) analyzeBinaryView(call *ast.CallExpr) Type {
	spec, ok := call.Func.(*ast.SpecializeExpr)
	if !ok || len(spec.TypeArgs) != 1 || len(call.Args) != 1 || call.NamedArgCount() != 0 || call.HasArgForward {
		a.errorf(call.Pos(), "binary_view[T] expects one target type and one positional view[u8]")
		return invalidType
	}
	source, ok := denseDViewType(a.analyzeExpr(call.Args[0]))
	if !ok || !SameType(source.Elem, a.namedTypes["u8"]) {
		a.errorf(call.Pos(), "binary_view requires a dense view[u8]")
		return invalidType
	}
	target := a.resolveType(spec.TypeArgs[0])
	if !a.checkBinaryLayout(call, "binary_view", target) {
		return invalidType
	}
	if !binaryTargetMatches(spec.TypeArgs[0], target) {
		a.errorf(call.Pos(), "binary_view requires an unrefined target whose every bit pattern is valid")
		return invalidType
	}
	return &OptionalType{Value: &ViewType{Elem: target, SurfaceName: "view", Region: source.Region}}
}
