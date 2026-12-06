package semantic

import (
	"elisacore/src/ast"
	"testing"
)

// Two modules may each declare a struct with the same name. The store scan must read a
// type spelling in the module that wrote it, not give up because the bare name is
// ambiguous: giving up made it assume the local may hold bytes and reject safe calls
// with a bogus dangling-reference error.
func TestStoreScanResolvesSameNamedStructsByModule(t *testing.T) {
	backendScope := &StructType{Name: "Backend.Scope"}
	grantScope := &StructType{Name: "Grants.Scope"}
	memoryScope := &StructType{Name: "Backend.Memory.Scope"}
	inBackend := &ast.FuncDecl{Name: "copy_scope"}
	inMemory := &ast.FuncDecl{Name: "read_body"}
	inNestedMemory := &ast.FuncDecl{Name: "walk"}
	topLevel := &ast.FuncDecl{Name: "main"}
	analyzer := &Analyzer{
		namedTypes: map[string]Type{
			"Backend.Scope":        backendScope,
			"Grants.Scope":         grantScope,
			"Backend.Memory.Scope": memoryScope,
			"Backend.Table":        &StructType{Name: "Backend.Table"},
		},
		funcDeclSymbols: map[*ast.FuncDecl]*Symbol{
			inBackend:      {Name: "Backend.copy_scope"},
			inMemory:       {Name: "Backend.Memory.read_body"},
			inNestedMemory: {Name: "Backend.Memory.Inner.walk"},
			topLevel:       {Name: "main"},
		},
	}
	cases := []struct {
		label string
		decl  *ast.FuncDecl
		name  string
		want  *StructType
	}{
		{"own module", inBackend, "Scope", backendScope},
		{"innermost module wins", inMemory, "Scope", memoryScope},
		{"enclosing module", inNestedMemory, "Scope", memoryScope},
		{"outer module's struct", inMemory, "Table", analyzer.namedTypes["Backend.Table"].(*StructType)},
		{"qualified spelling", topLevel, "Grants.Scope", grantScope},
		{"ambiguous outside every module", topLevel, "Scope", nil},
	}
	for _, c := range cases {
		if got := analyzer.storeScanStructNamed(c.decl, c.name); got != c.want {
			t.Errorf("%s: %q in %s resolved to %v, want %v", c.label, c.name, c.decl.Name, got, c.want)
		}
	}
}
