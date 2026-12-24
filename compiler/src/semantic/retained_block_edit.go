package semantic

import (
	"fmt"
	"maps"
	"strings"

	"elisacore/src/ast"
)

// A source file usually holds one block: `module M:` for a module of its own, or `extend M:`
// for one that another file declares. A new file therefore brings a block, and a deleted one
// takes its block along. An update adds and removes the members as it does in any block. An
// `extend` block declares nothing itself, since the module exists without it. A `module` block
// declares its name, which can give a path that is written elsewhere another meaning.

// retainedBlockChanges lists the blocks that only one of the two programs has.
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
	missing := func(file *ast.File, from, in map[*ast.NamespaceDecl]string) map[ast.Decl]bool {
		known := make(map[string]bool, len(in))
		for _, key := range in {
			known[key] = true
		}
		blocks := map[ast.Decl]bool{}
		for block, key := range from {
			if !known[key] && (block.Extend || block.Module) && !block.Const && !block.Private && file.DeclVisibility[block] != "private" {
				blocks[block] = true
			}
		}
		return blocks
	}
	return missing(old, oldKeys, currentKeys), missing(current, currentKeys, oldKeys)
}

// installAddedBlocks gives each added block an empty counterpart in the live file, which its
// members then join, and enters it in liveBlocks. It returns the lists that grew.
func (r *RetainedAnalysis) installAddedBlocks(file *ast.File, added []*ast.NamespaceDecl, memberOf map[ast.Decl]*ast.NamespaceDecl, liveBlocks map[ast.Decl]ast.Decl, appendedInto map[*ast.NamespaceDecl]bool) (top bool, err error) {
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
		if visibility := file.DeclVisibility[block]; visibility != "" {
			if r.a.declVisibility == nil {
				r.a.declVisibility = map[ast.Decl]string{}
			}
			r.a.declVisibility[&shell] = visibility
		}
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
				delete(r.a.declVisibility, decl)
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

// moduleNames lists the full names of the modules that blocks of FILE open, whether or not a
// `static if` around them selects them.
func moduleNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	var walk func(decls []ast.Decl, namespace string)
	walk = func(decls []ast.Decl, namespace string) {
		for _, decl := range decls {
			switch n := decl.(type) {
			case *ast.NamespaceDecl:
				full := joinQualifiedName(namespace, n.Name)
				names[full] = true
				walk(n.Decls, full)
			case *ast.StaticIfDecl:
				walk(n.Then, namespace)
				for _, branch := range n.Elifs {
					walk(branch.Body, namespace)
				}
				walk(n.Else, namespace)
			}
		}
	}
	walk(file.Decls, "")
	return names
}

// retainedModuleChanges is what the added and removed blocks do to the modules that exist:
// all of them after the edit, and the last names of those that came or went.
type retainedModuleChanges struct {
	declared map[string]bool
	names    map[string]bool
}

func (r *RetainedAnalysis) moduleChanges(file *ast.File, blocks retainedBlockChanges) retainedModuleChanges {
	changes := retainedModuleChanges{declared: r.a.declaredModules, names: map[string]bool{}}
	if !blocks.any() {
		return changes
	}
	before, after := moduleNames(r.pristine), moduleNames(file)
	changes.declared = maps.Clone(r.a.declaredModules)
	if changes.declared == nil {
		changes.declared = map[string]bool{}
	}
	last := func(name string) string { return name[strings.LastIndex(name, ".")+1:] }
	for name := range before {
		if !after[name] {
			delete(changes.declared, name)
			changes.names[last(name)] = true
		}
	}
	for name := range after {
		if !before[name] {
			changes.declared[name] = true
			changes.names[last(name)] = true
		}
	}
	return changes
}

// moduleUsers adds the unchanged functions whose bodies write the name of a module that came or
// went. A signature or another declaration that writes it needs the declaration phase again.
func (c retainedModuleChanges) moduleUsers(r *RetainedAnalysis, newDecls []ast.Decl, source []byte, comparison retainedComparison, paired retainedDeclarationPairing, plan retainedBodyDependencyPlan) (retainedBodyDependencyPlan, error) {
	if len(c.names) == 0 {
		return plan, nil
	}
	pattern := retainedNamesPattern(c.names)
	texts := make(map[ast.Decl]string, len(newDecls))
	for j, included := range retainedIncludedTails(newDecls, source, TreeMove{}.file) {
		texts[newDecls[j]] = comparison.newSpans[j] + included.Code
	}
	for _, pair := range paired.pairs {
		d := newDecls[pair[1]]
		if _, block := d.(*ast.NamespaceDecl); block {
			continue // its name is its own, and its members are declarations here too
		}
		text := texts[d]
		if fn, ok := d.(*ast.FuncDecl); ok {
			if !retainedNameTextMatch(text, c.names, pattern) {
				continue
			}
			text = retainedNormalized(retainedHeader(fn))
		}
		if retainedNameTextMatch(text, c.names, pattern) {
			return plan, fmt.Errorf("declaration at %s writes the name of an added or removed module", retainedLineKey(d.Pos()))
		}
	}
	planned := map[*ast.FuncDecl]bool{}
	for _, splice := range plan.splices {
		planned[splice.live] = true
	}
	for _, fn := range plan.removedLive {
		planned[fn] = true
	}
	for _, scoped := range r.decls {
		fn, ok := scoped.Decl.(*ast.FuncDecl)
		if !ok || planned[fn] {
			continue
		}
		current := comparison.pairedNew[fn]
		if current == nil || !retainedNameTextMatch(texts[current], c.names, pattern) {
			continue
		}
		plan.splices = append(plan.splices, retainedSplice{fn, current})
		plan.newTexts[current] = retainedText(current)
	}
	return plan, nil
}
