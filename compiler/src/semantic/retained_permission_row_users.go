package semantic

import "elisacore/src/ast"

// unchangedUserOfChangedRow names an unedited function that uses, as a value, an
// edited function whose post-body effect row differs from the one it had before
// the update. Such a body checked the old row as part of a function value's type,
// so the diagnostics retained for it may be stale. Calls need no recheck: the
// incremental permission solve re-reads the rows a call depends on. An empty name
// means no unedited body took a changed row as a value.
func (p *retainedPermissions) unchangedUserOfChangedRow(a *Analyzer, decls []scopedDecl, changed []scopedDecl) string {
	edited := map[*ast.FuncDecl]bool{}
	changedNames := map[string]bool{}
	for _, scoped := range changed {
		fn, ok := scoped.Decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		edited[fn] = true
		row := permissionDeclType(a, scoped)
		if row == nil {
			continue
		}
		if before, known := p.initial[row]; known && before.same(row) {
			continue
		}
		changedNames[fn.Name] = true
	}
	if len(changedNames) == 0 {
		return ""
	}
	for _, scoped := range decls {
		for _, fn := range bodyFunctions(scoped.Decl) {
			if fn != nil && fn.Body != nil && !edited[fn] && retainedUsesAsValue(fn, changedNames) {
				return fn.Name
			}
		}
	}
	return ""
}

// retainedUsesAsValue reports whether fn names any of names other than as the
// callee of a direct call, such as passing a function on as an argument.
func retainedUsesAsValue(fn *ast.FuncDecl, names map[string]bool) bool {
	statements := append(append([]ast.Stmt(nil), funcScanStmts(fn)...), funcDefaultArgStmts(fn)...)
	callees := map[*ast.Ident]bool{}
	walkStoreScanNodes(statements, func(node any) {
		if call, ok := node.(*ast.CallExpr); ok {
			if callee, ok := call.Func.(*ast.Ident); ok {
				callees[callee] = true
			}
		}
	})
	used := false
	walkStoreScanNodes(statements, func(node any) {
		if ident, ok := node.(*ast.Ident); ok && !callees[ident] && names[ident.Name] {
			used = true
		}
	})
	return used
}
