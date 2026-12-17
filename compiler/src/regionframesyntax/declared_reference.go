package regionframesyntax

import "elisacore/src/ast"

// DeclaredReference returns the variable a local declaration may take a plain reference to:
// `items` in `other = &items` and in `other: mutable darray[T]& = &items` (ADDRESSED), and
// `first` in `other = first`, which is a reference if `first` is one and a copy otherwise. It
// returns nil for an optional reference and for every other initializer.
func DeclaredReference(decl *ast.VarDeclStmt) (source *ast.Ident, addressed bool) {
	if decl == nil {
		return nil, false
	}
	if decl.Type != nil {
		if reference, optional := referenceForm(decl.Type); !reference || optional {
			return nil, false
		}
	}
	value := UnwrapRegionValue(decl.Value)
	if address, ok := value.(*ast.AddrOfExpr); ok && address != nil {
		value, addressed = UnwrapRegionValue(address.Operand), true
	}
	source, _ = value.(*ast.Ident)
	return source, addressed
}

// RegionContainerDeclarations returns the first declaration of each name at the top level of a
// region's body. The region gives a container an arena of its own by this declaration.
func RegionContainerDeclarations(body []ast.Stmt) map[string]*ast.VarDeclStmt {
	declarations := map[string]*ast.VarDeclStmt{}
	for _, stmt := range FlattenRegionTopLevel(body) {
		if decl, ok := stmt.(*ast.VarDeclStmt); ok && decl != nil && declarations[decl.Name] == nil {
			declarations[decl.Name] = decl
		}
	}
	return declarations
}

// FlattenRegionTopLevel flattens a region body through transparent effect-grant blocks (`can ...:`)
// so allocations declared inside them count as the region's top level — most function bodies wrap
// their allocations in a `can` block. It does NOT descend into loops/ifs/sub-regions, which are
// genuine sub-scopes rather than the region's own top level.
func FlattenRegionTopLevel(body []ast.Stmt) []ast.Stmt {
	out := make([]ast.Stmt, 0, len(body))
	for _, stmt := range body {
		if can, ok := stmt.(*ast.CanStmt); ok {
			out = append(out, FlattenRegionTopLevel(can.Body)...)
			continue
		}
		out = append(out, stmt)
	}
	return out
}
