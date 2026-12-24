package semantic

import (
	"fmt"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/retainedsyntax"
)

// retainedLoweredTree is the tree code generation walks when effect-helper specialization
// gave the program one (Result.LoweredFile). Its blocks are copies of the analyzed file's
// blocks, and specialized functions stand in place of some declarations and beside others.
// An update changes the analyzed file alone; the lowered tree is then put together anew from
// it, with what specialization made kept where it was. Code generation emits declarations in
// list order, so the order is part of the product.
type retainedLoweredTree struct {
	file *ast.File
	// copies pairs each block of the analyzed file with its copy, conditions pairs the
	// declaration-level `static if`s.
	copies     map[*ast.NamespaceDecl]*ast.NamespaceDecl
	conditions map[*ast.StaticIfDecl]*ast.StaticIfDecl
	held       map[ast.Decl]bool // analyzed declarations that the lowered tree has as they are
	replaced   map[ast.Decl]bool // analyzed declarations that specialized ones stand for
	// specialized holds what stands for a replaced declaration, or beside any other.
	specialized map[ast.Decl][]ast.Decl
	last        ast.Decl // the last top-level declaration; what every installation shares follows it
	// lifted names the analyzed functions the lowered tree replaced with specialized
	// bodies. A call of one is bound to a specialization when its caller is lowered.
	lifted map[string]bool
	// open is set when some specialized declaration has no certain origin. The tree then only
	// follows an update that leaves every declaration where it was.
	open    bool
	members map[ast.Decl]bool // of the analyzed file, at any depth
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
			for _, branch := range staticIfBranches(n) {
				retainedWalkBlockMembers(*branch, block, visit)
			}
		}
	}
}

// staticIfBranches lists the declaration lists of a `static if`, in source order.
func staticIfBranches(condition *ast.StaticIfDecl) []*[]ast.Decl {
	branches := []*[]ast.Decl{&condition.Then}
	for i := range condition.Elifs {
		branches = append(branches, &condition.Elifs[i].Body)
	}
	return append(branches, &condition.Else)
}

// loweredTree pairs the lowered tree with the analyzed file, or returns nil when code
// generation walks the analyzed file itself.
func (r *RetainedAnalysis) loweredTree() *retainedLoweredTree {
	if r.result == nil || r.result.LoweredFile == nil || r.result.LoweredFile == r.a.file {
		return nil
	}
	tree := &retainedLoweredTree{
		file:        r.result.LoweredFile,
		copies:      map[*ast.NamespaceDecl]*ast.NamespaceDecl{},
		conditions:  map[*ast.StaticIfDecl]*ast.StaticIfDecl{},
		held:        map[ast.Decl]bool{},
		replaced:    map[ast.Decl]bool{},
		specialized: map[ast.Decl][]ast.Decl{},
		lifted:      map[string]bool{},
		members:     map[ast.Decl]bool{},
	}
	tree.pair(r.a.file.Decls, tree.file.Decls)
	if top := r.a.file.Decls; len(top) != 0 {
		tree.last = top[len(top)-1]
	}
	retainedWalkBlockMembers(r.a.file.Decls, nil, func(_ *ast.NamespaceDecl, member ast.Decl) {
		tree.members[member] = true
		if fn, ok := member.(*ast.FuncDecl); ok && !tree.held[fn] {
			tree.lifted[fn.Name] = true
		}
	})
	return tree
}

// pair finds the origin of every declaration of one lowered list.
func (t *retainedLoweredTree) pair(analyzed, lowered []ast.Decl) {
	type blockKey struct {
		pos  lexer.Pos
		name string
	}
	blocks := map[blockKey]*ast.NamespaceDecl{}
	conditions := map[lexer.Pos]*ast.StaticIfDecl{}
	own := map[ast.Decl]bool{}
	for _, decl := range analyzed {
		own[decl] = true
		switch n := decl.(type) {
		case *ast.NamespaceDecl:
			blocks[blockKey{n.Position, n.Name}] = n
		case *ast.StaticIfDecl:
			conditions[n.Position] = n
		}
	}
	origins := make([]ast.Decl, len(lowered))
	for i, decl := range lowered {
		if own[decl] {
			origins[i] = decl
			t.held[decl] = true
			continue
		}
		switch n := decl.(type) {
		case *ast.NamespaceDecl:
			if original := blocks[blockKey{n.Position, n.Name}]; original != nil {
				origins[i] = original
				t.copies[original] = n
				t.pair(original.Decls, n.Decls)
			}
		case *ast.StaticIfDecl:
			if original := conditions[n.Position]; original != nil {
				origins[i] = original
				t.conditions[original] = n
				copied := staticIfBranches(n)
				for k, branch := range staticIfBranches(original) {
					if k < len(copied) {
						t.pair(*branch, *copied[k])
					}
				}
			}
		}
	}
	// What has no origin yet was made by specialization. It belongs to the next declaration
	// that it stands for, or else to the one it follows.
	next, current := 0, ast.Decl(nil)
	for i, decl := range lowered {
		if origins[i] != nil {
			for next < len(analyzed) && analyzed[next] != origins[i] {
				t.leave(analyzed[next])
				next++
			}
			current, next = origins[i], next+1
			continue
		}
		for ahead := next; ahead < len(analyzed) && !t.keeps(analyzed[ahead]); ahead++ {
			if specializationOf(decl, analyzed[ahead]) {
				for ; next < ahead; next++ {
					t.leave(analyzed[next])
				}
				current, next = analyzed[ahead], ahead+1
				t.replaced[current] = true
				break
			}
		}
		if current == nil {
			t.open = true
		}
		t.specialized[current] = append(t.specialized[current], decl)
	}
	for ; next < len(analyzed); next++ {
		t.leave(analyzed[next])
	}
}

// keeps reports whether the lowered tree has the declaration or a copy of it.
func (t *retainedLoweredTree) keeps(decl ast.Decl) bool {
	switch n := decl.(type) {
	case *ast.NamespaceDecl:
		return t.copies[n] != nil
	case *ast.StaticIfDecl:
		return t.conditions[n] != nil
	}
	return t.held[decl]
}

// leave notes a declaration that the lowered tree has nothing for. That is right for a helper
// nobody calls. A `static` declaration was expanded instead, into any number of others.
func (t *retainedLoweredTree) leave(decl ast.Decl) {
	switch decl.(type) {
	case *ast.FuncDecl, *ast.ImplDecl:
		t.replaced[decl] = true
	default:
		t.open = true
	}
}

// specializationOf reports whether made stands for original in the lowered tree.
func specializationOf(made, original ast.Decl) bool {
	switch n := original.(type) {
	case *ast.FuncDecl:
		fn, ok := made.(*ast.FuncDecl)
		return ok && strings.HasPrefix(fn.Name, "__effect_helper$") && strings.HasSuffix(fn.Name, "$"+n.Name)
	case *ast.ImplDecl:
		impl, ok := made.(*ast.ImplDecl)
		return ok && impl.Position == n.Position
	}
	return false
}

// accepts reports why a removed function cannot simply leave the lowered tree, or an added
// one enter it as written.
func (t *retainedLoweredTree) accepts(removed, added []*ast.FuncDecl) error {
	if t == nil {
		return nil
	}
	if t.open && len(removed)+len(added) != 0 {
		return fmt.Errorf("the places of specialized functions are not certain")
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

// shift moves what specialization made along with the declarations it was made from: its
// positions are theirs.
func (t *retainedLoweredTree) shift(a *Analyzer, shifter *retainedsyntax.Shifter, marks map[string][][2]int) {
	if t == nil || len(marks) == 0 {
		return
	}
	for original, made := range t.specialized {
		for _, decl := range made {
			switch n := decl.(type) {
			case *ast.FuncDecl:
				shifter.Decl(n)
				a.refreshRetainedFactPositions(a.functionAnalyses[n], marks)
			case *ast.ImplDecl: // a copy of the original, which shares its members
				if original != nil {
					n.Position = original.Pos()
				}
			}
		}
	}
}

// follow puts the lowered tree together from the analyzed file, whose declarations stand in
// source order. It reports why it cannot.
func (t *retainedLoweredTree) follow(analyzed *ast.File) error {
	if t == nil {
		return nil
	}
	if t.open {
		return t.keepPlaces(analyzed)
	}
	if top := analyzed.Decls; len(top) != 0 && top[len(top)-1] != t.last && len(t.specialized[t.last]) != 0 {
		return fmt.Errorf("the last declaration changed, which specialized functions follow")
	}
	remaining := len(t.specialized)
	var build func(decls []ast.Decl) []ast.Decl
	build = func(decls []ast.Decl) []ast.Decl {
		out := make([]ast.Decl, 0, len(decls))
		for _, decl := range decls {
			switch n := decl.(type) {
			case *ast.NamespaceDecl:
				copied := *n
				copied.Decls = build(n.Decls)
				out = append(out, &copied)
			case *ast.StaticIfDecl:
				copied := *n
				copied.Elifs = append([]ast.StaticElifDecl(nil), n.Elifs...)
				for _, branch := range staticIfBranches(&copied) {
					*branch = build(*branch)
				}
				out = append(out, &copied)
			default:
				if !t.replaced[decl] {
					out = append(out, decl)
				}
			}
			if made := t.specialized[decl]; len(made) != 0 {
				out = append(out, made...)
				remaining--
			}
		}
		return out
	}
	decls := build(analyzed.Decls)
	if remaining != 0 {
		return fmt.Errorf("a declaration is gone that specialized functions stand beside")
	}
	t.file.Decls = decls
	return nil
}

// keepPlaces moves the copied blocks along with their originals, and refuses an update that
// changed which declarations there are.
func (t *retainedLoweredTree) keepPlaces(analyzed *ast.File) error {
	count, known := 0, true
	retainedWalkBlockMembers(analyzed.Decls, nil, func(_ *ast.NamespaceDecl, member ast.Decl) {
		count++
		known = known && t.members[member]
	})
	if !known || count != len(t.members) {
		return fmt.Errorf("the places of specialized functions are not certain")
	}
	for original, copied := range t.copies {
		copied.Position = original.Position
	}
	for original, copied := range t.conditions {
		copied.Position = original.Position
	}
	return nil
}
