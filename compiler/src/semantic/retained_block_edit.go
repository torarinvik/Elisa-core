package semantic

import (
	"fmt"

	"elisacore/src/ast"
)

// A source file usually adds to a module that another one declares: it holds one `extend M:`
// block. A new file therefore brings a block, and a deleted one takes its block along. The
// block itself declares nothing, since the module exists without it; it holds its members and
// their `using` lines. An update adds and removes the members as it does in any block.

// retainedBlockChanges lists the `extend` blocks that only one of the two programs has.
type retainedBlockChanges struct {
	added, removed []*ast.NamespaceDecl
}

func (c retainedBlockChanges) any() bool { return len(c.added)+len(c.removed) != 0 }

// blockKeys names each block of a file by its source file, module and form.
func blockKeys(file *ast.File) map[*ast.NamespaceDecl]string {
	_, _, namespaces := retainedDeclarationScopes(file)
	keys := make(map[*ast.NamespaceDecl]string, len(namespaces))
	for block, name := range namespaces {
		keys[block] = fmt.Sprintf("%s|%s|%t %t %t", block.Position.File, name, block.Extend, block.Module, block.Private)
	}
	return keys
}

// retainedChangedBlocks finds the blocks whose key only one of the programs knows.
func retainedChangedBlocks(old, current *ast.File) (gone, fresh map[ast.Decl]bool) {
	oldKeys, currentKeys := blockKeys(old), blockKeys(current)
	missing := func(from, in map[*ast.NamespaceDecl]string) map[ast.Decl]bool {
		known := make(map[string]bool, len(in))
		for _, key := range in {
			known[key] = true
		}
		blocks := map[ast.Decl]bool{}
		for block, key := range from {
			if !known[key] && block.Extend && !block.Private {
				blocks[block] = true
			}
		}
		return blocks
	}
	return missing(oldKeys, currentKeys), missing(currentKeys, oldKeys)
}

// installAddedBlocks gives each added block an empty counterpart in the live file, which its
// members then join, and enters it in liveBlocks. It returns the lists that grew.
func (r *RetainedAnalysis) installAddedBlocks(added []*ast.NamespaceDecl, memberOf map[ast.Decl]*ast.NamespaceDecl, liveBlocks map[ast.Decl]ast.Decl, appendedInto map[*ast.NamespaceDecl]bool) (top bool, err error) {
	for _, block := range added {
		shell := *block
		shell.Decls = nil
		for _, member := range block.Decls {
			if using, ok := member.(*ast.UsingDecl); ok {
				copied := *using
				shell.Decls = append(shell.Decls, &copied)
			}
		}
		liveBlocks[block] = &shell
		parent := memberOf[block]
		if parent == nil {
			r.a.file.Decls = append(r.a.file.Decls, &shell)
			top = true
			continue
		}
		into, ok := liveBlocks[parent].(*ast.NamespaceDecl)
		if !ok {
			return top, fmt.Errorf("the module around the new block at %s is not in the analysis", retainedLineKey(block.Pos()))
		}
		into.Decls = append(into.Decls, &shell)
		appendedInto[into] = true
	}
	return top, nil
}

// liveCounterparts finds the live blocks of removed ones.
func (r *RetainedAnalysis) liveCounterparts(removed []*ast.NamespaceDecl) (map[ast.Decl]bool, error) {
	live := map[ast.Decl]bool{}
	if len(removed) == 0 {
		return live, nil
	}
	_, counterparts, why := r.a.retainedLiveUsings(r.a.file, r.pristine, nil)
	if why != "" {
		return nil, fmt.Errorf("a live block has no counterpart in the previous source%s", why)
	}
	for _, block := range removed {
		counterpart := counterparts[block]
		if counterpart == nil {
			return nil, fmt.Errorf("the removed block at %s is not in the analysis", retainedLineKey(block.Pos()))
		}
		live[counterpart] = true
	}
	return live, nil
}

// removeBlocks takes the blocks of removed files out of the live file. Their members are gone.
func (r *RetainedAnalysis) removeBlocks(gone map[ast.Decl]bool) {
	if len(gone) == 0 {
		return
	}
	var prune func(decls []ast.Decl) []ast.Decl
	prune = func(decls []ast.Decl) []ast.Decl {
		kept := decls[:0]
		for _, decl := range decls {
			if gone[decl] {
				continue
			}
			if block, ok := decl.(*ast.NamespaceDecl); ok {
				block.Decls = prune(block.Decls)
			}
			kept = append(kept, decl)
		}
		return kept
	}
	r.a.file.Decls = prune(r.a.file.Decls)
}
