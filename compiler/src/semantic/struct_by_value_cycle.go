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
// arguments, and into the arguments that the declaration stores inline (`next: Box[Node]`,
// where Box holds a T). Every instance of a declaration that reaches itself this way contains
// another instance of it, so no type argument makes the layout finite; nesting through a
// parameter (`Wrap[Wrap[i64]]`) stays legal.
//
// After reporting, every field that closes a cycle gets the invalid type, as an unknown field
// type does. Every edge of a cycle is such a field, so the type graph left behind is finite.
// Later passes recurse through struct fields with a depth limit only, and two self fields made
// those walks visit 2^limit nodes: one input ran for 43 hours before it was killed.
func (a *Analyzer) checkStructByValueCycles(decls []scopedDecl) {
	var cycleFields []structFieldRef
	inline := inlineTypeParams(decls, a.namedTypes)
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
			if !inline.reaches(root.Fields[field.Name].Type, root.Decl, map[*ast.StructDecl]bool{}) {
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

// inlineParams names, for each generic struct, the type parameters whose values it stores inline.
type inlineParams map[*ast.StructDecl]map[string]bool

// inlineTypeParams finds them. A parameter can be passed on to another generic struct, so the
// search goes over the declarations again until it finds no more.
func inlineTypeParams(decls []scopedDecl, named map[string]Type) inlineParams {
	inline := inlineParams{}
	for changed := true; changed; {
		changed = false
		for _, scoped := range decls {
			decl, ok := scoped.Decl.(*ast.StructDecl)
			if !ok || decl == nil {
				continue
			}
			structType, _ := named[joinQualifiedName(scoped.Namespace, decl.Name)].(*StructType)
			if structType == nil || structType.Decl == nil || len(structType.TypeParams) == 0 {
				continue
			}
			for _, field := range inlineFields(structType) {
				inline.walk(field, func(*StructType) {}, func(name string) {
					if !inline[structType.Decl][name] {
						if inline[structType.Decl] == nil {
							inline[structType.Decl] = map[string]bool{}
						}
						inline[structType.Decl][name] = true
						changed = true
					}
				})
			}
		}
	}
	return inline
}

// inlineFields lists the types of the fields that a struct stores in its own layout.
func inlineFields(structType *StructType) []Type {
	if structType.Decl == nil {
		return nil
	}
	var types []Type
	for _, field := range structType.Decl.Fields {
		if !field.Ghost && !field.IsTail && field.BitGroup == nil {
			types = append(types, structType.Fields[field.Name].Type)
		}
	}
	return types
}

// reaches reports whether a value of fieldType holds a target inline, at any depth.
func (inline inlineParams) reaches(fieldType Type, target *ast.StructDecl, visited map[*ast.StructDecl]bool) bool {
	found := false
	inline.walk(fieldType, func(child *StructType) {
		if found || child.Decl == nil {
			return
		}
		if child.Decl == target {
			found = true
			return
		}
		if visited[child.Decl] {
			return
		}
		visited[child.Decl] = true
		for _, field := range inlineFields(child) {
			found = found || inline.reaches(field, target, visited)
		}
	}, func(string) {})
	return found
}

// walk names the structs and type parameters that a field stores inline: directly, in an
// optional, a tuple or a fixed array (`Line[2]`), as an argument that a generic struct stores
// inline, and seen through a typestate wrapper. References and growable containers store
// their elements elsewhere.
func (inline inlineParams) walk(fieldType Type, onStruct func(*StructType), onParam func(string)) {
	switch tt := StripAggregateStateType(fieldType).(type) {
	case *StructType:
		onStruct(tt)
	case *TypeParamType:
		onParam(tt.Name)
	case *ArrayType:
		inline.walk(tt.Elem, onStruct, onParam)
	case *OptionalType:
		inline.walk(tt.Value, onStruct, onParam)
	case *TupleType:
		for _, field := range tt.Fields {
			inline.walk(field.Type, onStruct, onParam)
		}
	case *GenericInstanceType:
		base, _ := tt.Base.(*StructType)
		if base == nil {
			return
		}
		onStruct(base)
		bindings := genericBindingsForStructInstance(base, tt.Args)
		for _, name := range base.TypeParams {
			if argument := bindings[name]; argument != nil && inline[base.Decl][name] {
				inline.walk(argument, onStruct, onParam)
			}
		}
	}
}
