package semantic

import (
	"fmt"

	"elisacore/src/ast"
)

// An update adds a type by running the phases of the declaration analysis over it alone. That
// is sound for a type that no declaration named before: a plain struct, an enum with nothing
// but its variants, and a `const enum` with a storage type and literal values.

func retainedTypeDeclName(decl ast.Decl) string {
	switch n := decl.(type) {
	case *ast.StructDecl:
		return n.Name
	case *ast.EnumDecl:
		return n.Name
	case *ast.ConstEnumDecl:
		return n.Name
	}
	return ""
}

// retainedPlainEnumName is the name of an enum that an update can add, or "".
func retainedPlainEnumName(decl ast.Decl) string {
	switch n := decl.(type) {
	case *ast.EnumDecl:
		if retainedPlainEnum(n) {
			return n.Name
		}
	case *ast.ConstEnumDecl:
		if n.Foreign || n.Open || n.Storage == nil || !retainedPrimitiveEnumStorage(n.Storage) {
			return ""
		}
		for _, member := range n.Members {
			if member.Value != nil && !retainedClosedConstEnumValue(member.Value) {
				return ""
			}
		}
		return n.Name
	}
	return ""
}

// retainedEnumValueCount counts the constants that the declaration phase records for a new enum.
func retainedEnumValueCount(decl ast.Decl) int {
	switch n := decl.(type) {
	case *ast.EnumDecl:
		return retainedConstVariantCount(n, false)
	case *ast.ConstEnumDecl:
		return len(n.Members)
	}
	return 0
}

// retainedAddedEnumsArePlain refuses a new enum that needs a store for its values, or makes
// another one need it: how an enum is represented follows from all of them together.
func retainedAddedEnumsArePlain(added, oldDecls, newDecls []ast.Decl) error {
	for _, decl := range added {
		if _, isEnum := decl.(*ast.EnumDecl); isEnum {
			if !retainedEnumStoreSetsEqual(oldDecls, newDecls) {
				return fmt.Errorf("an added enum changes which enums are recursive or store-backed")
			}
			return nil
		}
	}
	return nil
}

// declareAddedTypes declares new types that already stand in the live program.
func (a *Analyzer) declareAddedTypes(added []scopedDecl) {
	var constEnums []scopedDecl
	for _, scoped := range added {
		if _, ok := scoped.Decl.(*ast.ConstEnumDecl); ok {
			constEnums = append(constEnums, scoped)
		}
	}
	a.collectConstValues(constEnums)
	a.collectNamedTypes(added)
	a.populateConstEnumMembers(constEnums)
	a.populateEnumVariants(added)
	a.populateStructFields(added)
	a.collectValueSymbols(constEnums)
	a.clearRetainedTypeMemos()
}
