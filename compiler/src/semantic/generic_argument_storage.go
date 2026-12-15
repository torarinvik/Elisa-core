package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// genericArgumentStorage tells which type arguments of a generic struct its values hold.
// `Resume[i64, Step]` keeps only function pointers that mention Step, so an enum Step
// with such a payload does not contain itself, while `Box[Step]` with a `value: T` does.
type genericArgumentStorage struct {
	structs map[string][]*ast.StructDecl // by last name segment
	answers map[storedParameter]bool
}

type storedParameter struct {
	decl  *ast.StructDecl
	index int
}

func newGenericArgumentStorage(decls []scopedDecl) *genericArgumentStorage {
	storage := &genericArgumentStorage{structs: map[string][]*ast.StructDecl{}, answers: map[storedParameter]bool{}}
	for _, scoped := range decls {
		if decl, ok := scoped.Decl.(*ast.StructDecl); ok && decl != nil {
			storage.structs[decl.Name] = append(storage.structs[decl.Name], decl)
		}
	}
	return storage
}

// holds reports whether a value of typ may hold a value of its type argument at index. A
// type that is not a known struct is assumed to hold every argument.
func (s *genericArgumentStorage) holds(typ *ast.GenericType, index int) bool {
	decls := s.structs[simpleTypeNameSegment(typ.Name)]
	if len(decls) == 0 {
		return true
	}
	for _, decl := range decls {
		if len(decl.TypeParams) != len(typ.Args) || s.parameterIsStored(storedParameter{decl, index}) {
			return true
		}
	}
	return false
}

func (s *genericArgumentStorage) parameterIsStored(parameter storedParameter) bool {
	if answer, known := s.answers[parameter]; known {
		return answer
	}
	s.answers[parameter] = false // A struct that only holds itself stores nothing more.
	for _, field := range parameter.decl.Fields {
		if s.storesNamed(field.Type, parameter.decl.TypeParams[parameter.index]) {
			s.answers[parameter] = true
			break
		}
	}
	return s.answers[parameter]
}

func (s *genericArgumentStorage) storesNamed(typ ast.TypeExpr, name string) bool {
	switch n := typ.(type) {
	case *ast.NamedType:
		return n.Name == name
	case *ast.GenericType:
		for i, arg := range n.Args {
			if s.storesNamed(arg, name) && s.holds(n, i) {
				return true
			}
		}
		return false
	case *ast.MutableType:
		return s.storesNamed(n.Elem, name)
	case *ast.FuncTypeExpr, *ast.RefType:
		return false
	default:
		mentions := false
		walkSyntax(reflect.ValueOf(typ), func(node any) {
			named, ok := node.(*ast.NamedType)
			mentions = mentions || ok && named.Name == name
		})
		return mentions
	}
}
