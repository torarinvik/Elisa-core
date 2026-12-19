package semantic

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// retainedLoweredTree is the tree code generation walks when effect-helper specialization
// gave the program one (Result.LoweredFile). Its blocks are copies of the analyzed
// file's blocks, so a function removed from or added to the analyzed file has to leave or
// enter the copy as well.
type retainedLoweredTree struct {
	file   *ast.File
	blocks map[retainedLoweredBlockKey]*ast.NamespaceDecl
	// lifted names the analyzed functions the lowered tree replaced with specialized
	// bodies. A call of one is bound to a specialization when its caller is lowered.
	lifted map[string]bool
	held   map[*ast.FuncDecl]bool
}

type retainedLoweredBlockKey struct {
	pos  lexer.Pos
	name string
}

// retainedWalkBlockMembers visits every declaration list of a tree: the file's own, each
// block's, and each branch of a declaration-level `static if`.
func retainedWalkBlockMembers(decls []ast.Decl, block *ast.NamespaceDecl, visit func(block *ast.NamespaceDecl, member ast.Decl)) {
	for _, decl := range decls {
		visit(block, decl)
		switch n := decl.(type) {
		case *ast.NamespaceDecl:
			retainedWalkBlockMembers(n.Decls, n, visit)
		case *ast.StaticIfDecl:
			retainedWalkBlockMembers(n.Then, block, visit)
			for _, branch := range n.Elifs {
				retainedWalkBlockMembers(branch.Body, block, visit)
			}
			retainedWalkBlockMembers(n.Else, block, visit)
		}
	}
}

// loweredTree indexes the lowered tree, or returns nil when code generation walks the
// analyzed file itself.
func (r *RetainedAnalysis) loweredTree() *retainedLoweredTree {
	if r.result == nil || r.result.LoweredFile == nil || r.result.LoweredFile == r.a.file {
		return nil
	}
	tree := &retainedLoweredTree{
		file:   r.result.LoweredFile,
		blocks: map[retainedLoweredBlockKey]*ast.NamespaceDecl{},
		lifted: map[string]bool{},
		held:   map[*ast.FuncDecl]bool{},
	}
	retainedWalkBlockMembers(tree.file.Decls, nil, func(_ *ast.NamespaceDecl, member ast.Decl) {
		switch n := member.(type) {
		case *ast.NamespaceDecl:
			tree.blocks[retainedLoweredBlockKey{n.Position, n.Name}] = n
		case *ast.FuncDecl:
			tree.held[n] = true
		}
	})
	retainedWalkBlockMembers(r.a.file.Decls, nil, func(_ *ast.NamespaceDecl, member ast.Decl) {
		if fn, ok := member.(*ast.FuncDecl); ok && !tree.held[fn] {
			tree.lifted[fn.Name] = true
		}
	})
	return tree
}

// accepts reports why a removed function cannot simply leave the lowered tree, or an added
// one enter it as written.
func (t *retainedLoweredTree) accepts(removed, added []*ast.FuncDecl) error {
	if t == nil {
		return nil
	}
	for _, fn := range removed {
		if !t.held[fn] {
			return fmt.Errorf("removed %s was specialized for an effect handler", fn.Name)
		}
	}
	for _, fn := range added {
		if retainedMentionsAny(fn, t.lifted) {
			return fmt.Errorf("added %s mentions a function specialized for an effect handler", fn.Name)
		}
	}
	return nil
}

// removeFunctions takes the removed functions out of the lowered tree.
func (t *retainedLoweredTree) removeFunctions(removed []*ast.FuncDecl) {
	if t == nil || len(removed) == 0 {
		return
	}
	gone := map[*ast.FuncDecl]bool{}
	for _, fn := range removed {
		gone[fn] = true
		delete(t.held, fn)
	}
	var prune func(decls []ast.Decl) []ast.Decl
	prune = func(decls []ast.Decl) []ast.Decl {
		out := decls[:0]
		for _, decl := range decls {
			switch n := decl.(type) {
			case *ast.NamespaceDecl:
				n.Decls = prune(n.Decls)
			case *ast.StaticIfDecl:
				n.Then, n.Else = prune(n.Then), prune(n.Else)
				for i := range n.Elifs {
					n.Elifs[i].Body = prune(n.Elifs[i].Body)
				}
			case *ast.FuncDecl:
				if gone[n] {
					continue
				}
			}
			out = append(out, decl)
		}
		return out
	}
	t.file.Decls = prune(t.file.Decls)
}

// addFunctions places each added function of the analyzed file in the lowered copy of
// its block. It reports false when a block has no copy.
func (t *retainedLoweredTree) addFunctions(analyzed *ast.File, added []scopedDecl) bool {
	if t == nil || len(added) == 0 {
		return true
	}
	fresh := map[*ast.FuncDecl]bool{}
	for _, sd := range added {
		if fn, ok := sd.Decl.(*ast.FuncDecl); ok {
			fresh[fn] = true
		}
	}
	placed := true
	retainedWalkBlockMembers(analyzed.Decls, nil, func(block *ast.NamespaceDecl, member ast.Decl) {
		fn, ok := member.(*ast.FuncDecl)
		if !ok || !fresh[fn] || t.held[fn] {
			return
		}
		t.held[fn] = true
		if block == nil {
			t.file.Decls = append(t.file.Decls, fn)
			return
		}
		copied := t.blocks[retainedLoweredBlockKey{block.Position, block.Name}]
		if copied == nil {
			placed = false
			return
		}
		copied.Decls = append(copied.Decls, fn)
	})
	return placed
}
