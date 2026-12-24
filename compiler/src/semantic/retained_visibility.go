package semantic

import (
	"fmt"

	"elisacore/src/ast"
)

// A `public:` or `private:` line stands above the declarations it is about and is no text of
// theirs. Who may name a declaration is settled with the declaration phase, for every reader at
// once, so a declaration that changes sides needs a full analysis.
func retainedVisibilityKept(old, current *ast.File, oldDecls, newDecls []ast.Decl, pairs [][2]int) error {
	private := func(decl ast.Decl) bool {
		block, ok := decl.(*ast.NamespaceDecl)
		return ok && block.Private
	}
	for _, pair := range pairs {
		before, after := oldDecls[pair[0]], newDecls[pair[1]]
		if old.DeclVisibility[before] != current.DeclVisibility[after] || private(before) != private(after) {
			return fmt.Errorf("the visibility of the declaration at %s changed", retainedLineKey(after.Pos()))
		}
	}
	return nil
}
