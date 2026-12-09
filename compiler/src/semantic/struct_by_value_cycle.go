package semantic

import "elisacore/src/ast"

// checkStructByValueCycles rejects a struct that contains itself by value, directly
// (`struct A: a: A`) or through other structs (`A{b: B}`, `B{a: A}`). Such a type has no
// finite layout; the analyzer used to accept it and the LLVM backend then recursed through
// lowerType/ensureStructBody until a fatal Go stack overflow. Mirrors the enum rule
// ("cannot contain %q by value; use a reference type instead"). Fields are walked in
// declaration order (st.Fields is a map) so the reported field is deterministic.
//
// Generic structs are checked at the declaration level: a field naming an instance of a
// struct declaration (`left: Node[T]`, `left: Node[Box[T]]`) is followed whatever its type
// arguments, while a field typed by a type parameter is not. Every instance of a declaration
// that reaches itself this way contains another instance of it, so no type argument makes the
// layout finite; nesting through a parameter (`Wrap[Wrap[i64]]`) stays legal.
//
// After reporting, every field that closes a cycle gets the invalid type, as an unknown field
// type does. Every edge of a cycle is such a field, so the type graph left behind is finite.
// Later passes recurse through struct fields with a depth limit only, and two self fields made
// those walks visit 2^limit nodes: one input ran for 43 hours before it was killed.
func (a *Analyzer) checkStructByValueCycles(decls []scopedDecl) {
	var cycleFields []structFieldRef
	for _, scoped := range decls {
		decl, ok := scoped.Decl.(*ast.StructDecl)
		if !ok || decl == nil {
			continue
		}
		root, _ := a.namedTypes[joinQualifiedName(scoped.Namespace, decl.Name)].(*StructType)
		if root == nil || root.Builtin || root.Decl == nil {
			continue
		}
		reported := false
		for _, field := range decl.Fields {
			if field.Ghost || field.IsTail || field.BitGroup != nil {
				continue
			}
			child := byValueStructField(root.Fields[field.Name].Type)
			if child == nil {
				continue
			}
			if child.Decl != root.Decl && !structReachesByValue(child, root.Decl, map[*ast.StructDecl]bool{}) {
				continue
			}
			if !reported {
				a.errorf(field.Position, "struct %q cannot contain %q by value; use a reference type instead", decl.Name, decl.Name)
				reported = true
			}
			cycleFields = append(cycleFields, structFieldRef{owner: root, name: field.Name})
		}
	}
	// Cut only after every struct is checked, so each member of a mutual cycle is reported.
	for _, ref := range cycleFields {
		field := ref.owner.Fields[ref.name]
		field.Type = invalidType
		ref.owner.Fields[ref.name] = field
	}
}

type structFieldRef struct {
	owner *StructType
	name  string
}

func structReachesByValue(from *StructType, target *ast.StructDecl, visited map[*ast.StructDecl]bool) bool {
	if from == nil || from.Decl == nil || visited[from.Decl] {
		return false
	}
	visited[from.Decl] = true
	for _, field := range from.Decl.Fields {
		if field.Ghost || field.IsTail || field.BitGroup != nil {
			continue
		}
		child := byValueStructField(from.Fields[field.Name].Type)
		if child == nil {
			continue
		}
		if child.Decl == target || structReachesByValue(child, target, visited) {
			return true
		}
	}
	return false
}

// byValueStructField returns the struct a field stores inline: a plain struct type, an
// instance of a generic struct or a fixed array of either (`Line[2]`), seen through a
// typestate wrapper. References, optionals, growable containers and type parameters store no
// struct inline and yield nil.
func byValueStructField(fieldType Type) *StructType {
	switch tt := StripAggregateStateType(fieldType).(type) {
	case *StructType:
		return tt
	case *ArrayType:
		return byValueStructField(tt.Elem)
	case *GenericInstanceType:
		base, _ := tt.Base.(*StructType)
		return base
	default:
		return nil
	}
}
