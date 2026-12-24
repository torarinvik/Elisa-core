package semantic

import (
	"elisacore/src/lexer"
	"fmt"
	"slices"
	"sort"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/unparse"
)

// A retained update accepts adding or removing a wildcard `using M` line. The scratch
// declaration phase already resolved every signature, field and const under the new
// usings, and the pre-body fingerprint compares those results. What remains is body
// resolution: a bare name `x` gains or loses the candidate `M.x`, so every function in
// the line's scope that mentions a member name of M is re-analyzed, and every
// declaration in that scope takes its new usings. Member and alias forms register
// program-wide aliases and still fall back.

// retainedWildcardUsing: a `using M` line, the one form whose effect is its block's usings.
func retainedWildcardUsing(d ast.Decl) bool {
	u, ok := d.(*ast.UsingDecl)
	return ok && u.Member == "" && u.Alias == ""
}

// retainedDeclUsings computes each declaration's usings as flattenScopedDeclsWithVisibility
// does: a block's inherited usings plus its own wildcard `using` lines, wherever they stand
// in the block.
func (a *Analyzer) retainedDeclUsings(file *ast.File) map[ast.Decl][]string {
	out, _, _ := a.retainedLiveUsings(file, file, nil)
	return out
}

// retainedLiveUsings computes the edited program's usings for every live declaration,
// synthesized ones included. The live and edited block trees are walked together: each live
// block takes its `using` lines from its edited counterpart, the next block of the same kind
// and name in the same parent (block positions are not kept current across updates, so they
// cannot pair them). It also returns each edited block's live counterpart, and reports the
// first live block with no counterpart. It passes over the blocks in unpaired, live or edited.
func (a *Analyzer) retainedLiveUsings(live, edited *ast.File, unpaired map[ast.Decl]bool) (map[ast.Decl][]string, map[ast.Decl]ast.Decl, string) {
	out := map[ast.Decl][]string{}
	liveOf := map[ast.Decl]ast.Decl{}
	containerKey := func(d ast.Decl) (string, bool) {
		switch n := d.(type) {
		case *ast.NamespaceDecl:
			return "module " + n.Name, true
		case *ast.StaticIfDecl:
			return "static-if", true
		}
		return "", false
	}
	var walk func(liveDecls, editedDecls []ast.Decl, namespace string, inherited []string) string
	walk = func(liveDecls, editedDecls []ast.Decl, namespace string, inherited []string) string {
		var block []string
		counterparts := map[string][]ast.Decl{}
		for _, d := range editedDecls {
			if retainedWildcardUsing(d) {
				using := d.(*ast.UsingDecl)
				block = append(block, a.resolveUsingPath(moduleAliasPath{scope: namespace, name: using.Name, written: using.Pos()}))
			}
			if key, ok := containerKey(d); ok && !unpaired[d] {
				counterparts[key] = append(counterparts[key], d)
			}
		}
		effective := dedupeQualifiedNames(append(append([]string(nil), inherited...), block...))
		for _, d := range liveDecls {
			if unpaired[d] {
				continue
			}
			key, isContainer := containerKey(d)
			if !isContainer {
				if _, skip := d.(*ast.UsingDecl); !skip {
					if _, skip := d.(*ast.ImportDecl); !skip {
						out[d] = effective
					}
				}
				continue
			}
			if len(counterparts[key]) == 0 {
				return fmt.Sprintf(" (%s at %s)", key, retainedLineKey(d.Pos()))
			}
			m := counterparts[key][0]
			counterparts[key] = counterparts[key][1:]
			liveOf[m] = d
			var why string
			switch n := d.(type) {
			case *ast.NamespaceDecl:
				why = walk(n.Decls, m.(*ast.NamespaceDecl).Decls, joinQualifiedName(namespace, n.Name), effective)
			case *ast.StaticIfDecl:
				why = walk(a.activeDeclBranchInNamespace(n, namespace), a.activeDeclBranchInNamespace(m.(*ast.StaticIfDecl), namespace), namespace, effective)
			}
			if why != "" {
				return why
			}
		}
		return ""
	}
	why := walk(live.Decls, edited.Decls, "", nil)
	return out, liveOf, why
}

// retainedUsingMembers lists the bare names a `using` of each target can resolve: the
// undotted remainder of every declared name under the target.
func (a *Analyzer) retainedUsingMembers(targets map[string]bool, extra []string) map[string]bool {
	members := map[string]bool{}
	for _, name := range extra {
		members[name] = true
	}
	add := func(key string) {
		dot := strings.LastIndex(key, ".")
		if dot <= 0 || !targets[key[:dot]] {
			return
		}
		members[key[dot+1:]] = true
	}
	for key := range a.globalScope.Symbols {
		add(key)
	}
	for key := range a.namedTypes {
		add(key)
	}
	for key := range a.constValues {
		add(key)
	}
	for key := range a.permissions {
		add(key)
	}
	for key := range a.declaredModules {
		add(key)
	}
	return members
}

// retainedUnshadowedMembers drops the members a function in namespace cannot resolve through
// a using. Lexical candidates (the namespace and its ancestors) come before every using, so a
// member is shadowed when one lexical name exists in each table any changed target's member
// is in, and no overload set (which gathers every candidate) is involved.
func (a *Analyzer) retainedUnshadowedMembers(members, targets map[string]bool, extra []string, namespace string) map[string]bool {
	if namespace == "" {
		return members
	}
	tables := []func(string) bool{
		func(k string) bool { _, ok := a.globalScope.Symbols[k]; return ok },
		func(k string) bool { _, ok := a.namedTypes[k]; return ok },
		func(k string) bool { _, ok := a.constValues[k]; return ok },
		func(k string) bool { _, ok := a.permissions[k]; return ok },
		func(k string) bool { return a.declaredModules[k] },
	}
	out := map[string]bool{}
	for name := range members {
		if slices.Contains(extra, name) || len(a.ufcsFunctionsByName[name]) >= 2 || !a.retainedLexicallyShadowed(name, targets, namespace, tables) {
			out[name] = true
		}
	}
	return out
}

func (a *Analyzer) retainedLexicallyShadowed(name string, targets map[string]bool, namespace string, tables []func(string) bool) bool {
	var needed []func(string) bool
	for _, has := range tables {
		for target := range targets {
			key := joinQualifiedName(target, name)
			if len(a.ufcsFunctionsByName[key]) >= 2 {
				return false
			}
			if has(key) {
				needed = append(needed, has)
				break
			}
		}
	}
	for lexical := namespace; lexical != ""; {
		key := joinQualifiedName(lexical, name)
		if len(a.ufcsFunctionsByName[key]) >= 2 {
			return false
		}
		covered := len(needed) != 0
		for _, has := range needed {
			covered = covered && has(key)
		}
		if covered {
			return true
		}
		if dot := strings.LastIndex(lexical, "."); dot >= 0 {
			lexical = lexical[:dot]
		} else {
			lexical = ""
		}
	}
	return false
}

// retainedIdentTokens returns the [start, end) offsets of every identifier-shaped token
// (`[A-Za-z_][A-Za-z0-9_]*`) in span.
func retainedIdentTokens(span string) [][2]int {
	var out [][2]int
	for i := 0; i < len(span); {
		c := span[i]
		if c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z' {
			j := i + 1
			for j < len(span) {
				d := span[j]
				if d == '_' || d|0x20 >= 'a' && d|0x20 <= 'z' || d >= '0' && d <= '9' {
					j++
					continue
				}
				break
			}
			out = append(out, [2]int{i, j})
			i = j
			continue
		}
		if c >= '0' && c <= '9' {
			// A number's digits and suffix are not an identifier.
			for i < len(span) && (span[i] == '_' || span[i]|0x20 >= 'a' && span[i]|0x20 <= 'z' || span[i] >= '0' && span[i] <= '9') {
				i++
			}
			continue
		}
		i++
	}
	return out
}

// retainedSpanMentions reports whether a declaration's source text holds any of names as
// a token. Text, unlike the body walk, also sees type annotations; comments only make the
// check conservative.
// retainedSpanMentions reports whether span may resolve one of names through a using: a bare
// name or a UFCS call (`x.name(`). A field access (`x.name` not called) and text in a comment
// or string never resolve through a using.
//
// qualifiers holds the bare names of types and modules: after `Q.` (an enum variant, a module
// member) a name is qualified, never a UFCS call.
func retainedSpanMentions(span string, names, qualifiers map[string]bool) bool {
	toks := retainedIdentTokens(span)
	for i, loc := range toks {
		if !names[span[loc[0]:loc[1]]] || retainedInCommentOrString(span, loc[0]) {
			continue
		}
		if loc[0] > 0 && span[loc[0]-1] == '.' && (loc[0] < 2 || span[loc[0]-2] != '.') {
			rest := strings.TrimLeft(span[loc[1]:], " ")
			if !strings.HasPrefix(rest, "(") && !strings.HasPrefix(rest, "[") {
				continue
			}
			if i > 0 && toks[i-1][1] == loc[0]-1 && qualifiers[span[toks[i-1][0]:toks[i-1][1]]] {
				continue
			}
		}
		return true
	}
	return false
}

// retainedQualifierNames is the bare name of every named type and module.
func (a *Analyzer) retainedQualifierNames() map[string]bool {
	out := map[string]bool{}
	add := func(key string) {
		if dot := strings.LastIndex(key, "."); dot >= 0 {
			key = key[dot+1:]
		}
		if key != "" && key[0] >= 'A' && key[0] <= 'Z' {
			out[key] = true
		}
	}
	for key := range a.namedTypes {
		add(key)
	}
	for key := range a.declaredModules {
		add(key)
	}
	return out
}

// retainedInCommentOrString reports whether offset at falls in a `#` comment or a quoted
// literal on its line.
func retainedInCommentOrString(span string, at int) bool {
	start := strings.LastIndexByte(span[:at], '\n') + 1
	var quote byte
	for i := start; i < at; i++ {
		c := span[i]
		switch {
		case quote != 0 && c == '\\':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == 0 && c == '#':
			return true
		}
	}
	return quote != 0
}

// retainedUsingChange is one live declaration whose usings an edit changes.
type retainedUsingChange struct {
	index   int // in r.decls
	usings  []string
	mention bool // a function whose text names a member of a changed target
}

// findUsingChanges returns the live declarations whose usings the edit changes, marking the
// functions whose text mentions an affected member. newOf pairs a live declaration with its
// edited form; spanOf gives its old and new source text. A synthesized function has no edited
// form and is read from its own formatted text.
func (r *RetainedAnalysis) findUsingChanges(file *ast.File, newOf func(ast.Decl) ast.Decl, spanOf func(ast.Decl) (string, string), extraMembers []string, unpaired map[ast.Decl]bool) ([]retainedUsingChange, string) {
	a := r.a
	newUsings, _, why := a.retainedLiveUsings(a.file, file, unpaired)
	if why != "" {
		return nil, "a block holding a changed using has no edited counterpart" + why
	}
	goneWithBlock := map[ast.Decl]bool{}
	for block := range unpaired {
		if block, ok := block.(*ast.NamespaceDecl); ok {
			retainedWalkBlockMembers(block.Decls, block, func(_ *ast.NamespaceDecl, member ast.Decl) { goneWithBlock[member] = true })
		}
	}
	var changes []retainedUsingChange
	targets := map[string]bool{}
	for k, sd := range r.decls {
		usings, ok := newUsings[sd.Decl]
		if !ok && goneWithBlock[sd.Decl] {
			continue
		}
		if !ok {
			return nil, fmt.Sprintf("usings of %T at %s not found", sd.Decl, retainedLineKey(sd.Decl.Pos()))
		}
		if slices.Equal(usings, sd.Usings) {
			continue
		}
		for _, u := range usings {
			if !slices.Contains(sd.Usings, u) {
				targets[u] = true
			}
		}
		for _, u := range sd.Usings {
			if !slices.Contains(usings, u) {
				targets[u] = true
			}
		}
		changes = append(changes, retainedUsingChange{index: k, usings: usings})
	}
	if len(changes) == 0 {
		return nil, ""
	}
	members := a.retainedUsingMembers(targets, extraMembers)
	qualifiers := a.retainedQualifierNames()
	unshadowed := map[string]map[string]bool{} // namespace -> members a lexical name does not shadow
	for k := range changes {
		sd := r.decls[changes[k].index]
		fn, isFn := sd.Decl.(*ast.FuncDecl)
		if !isFn {
			continue
		}
		names, ok := unshadowed[sd.Namespace]
		if !ok {
			names = a.retainedUnshadowedMembers(members, targets, extraMembers, sd.Namespace)
			unshadowed[sd.Namespace] = names
		}
		if len(names) == 0 {
			continue
		}
		oldSpan, newSpan := spanOf(fn)
		if newOf(fn) == nil {
			oldSpan = unparse.FormatDecl(fn)
		}
		changes[k].mention = retainedSpanMentions(oldSpan, names, qualifiers) || retainedSpanMentions(newSpan, names, qualifiers)
	}
	return changes, ""
}

// applyUsingChanges installs the new usings in the live analysis.
func (r *RetainedAnalysis) applyUsingChanges(changes []retainedUsingChange, scoped map[*ast.FuncDecl]scopedDecl) {
	a := r.a
	for _, c := range changes {
		r.decls[c.index].Usings = c.usings
		if fn, ok := r.decls[c.index].Decl.(*ast.FuncDecl); ok {
			a.funcDeclUsings[fn] = append([]string(nil), c.usings...)
			if sd, known := scoped[fn]; known {
				sd.Usings = c.usings
				scoped[fn] = sd
			}
		}
	}
}

// retainedOwnerIndex maps a source position to the function declared most recently before it
// in its file, by the start lines functions had when it was built.
type retainedOwnerIndex map[string][]retainedOwnerLine

type retainedOwnerLine struct {
	line, offset int
	fn           *ast.FuncDecl
	shift        int // bytes the function moved by in the edited program
}

// Declarations the edit added sit at their new positions and own no recorded diagnostic.
func retainedDiagnosticOwners(decls, added []scopedDecl, newOf func(ast.Decl) ast.Decl) retainedOwnerIndex {
	skip := make(map[ast.Decl]bool, len(added))
	for _, sd := range added {
		skip[sd.Decl] = true
	}
	idx := retainedOwnerIndex{}
	add := func(fn *ast.FuncDecl) {
		shift := 0
		if nf, ok := newOf(fn).(*ast.FuncDecl); ok && nf != nil {
			shift = nf.Pos().Offset - fn.Pos().Offset
		}
		idx[fn.Pos().File] = append(idx[fn.Pos().File], retainedOwnerLine{fn.Pos().Line, fn.Pos().Offset, fn, shift})
	}
	for _, sd := range decls {
		if skip[sd.Decl] {
			continue
		}
		switch n := sd.Decl.(type) {
		case *ast.FuncDecl:
			add(n)
		case *ast.ImplDecl:
			for _, m := range n.Members {
				if fn, ok := m.(*ast.FuncDecl); ok {
					add(fn)
				}
			}
		}
	}
	for _, fns := range idx {
		sort.SliceStable(fns, func(i, j int) bool { return fns[i].line < fns[j].line })
	}
	return idx
}

func (idx retainedOwnerIndex) owner(pos lexer.Pos) *ast.FuncDecl {
	fn, _ := idx.ownerAt(pos)
	return fn
}

// ownerAt also returns how many bytes the owner moved by in the edited program.
func (idx retainedOwnerIndex) ownerAt(pos lexer.Pos) (*ast.FuncDecl, int) {
	fns := idx[pos.File]
	i := sort.Search(len(fns), func(i int) bool { return fns[i].line > pos.Line })
	if i == 0 {
		return nil, 0
	}
	return fns[i-1].fn, fns[i-1].shift
}

func (idx retainedOwnerIndex) shiftOf(fn *ast.FuncDecl) int {
	for _, o := range idx[fn.Pos().File] {
		if o.fn == fn {
			return o.shift
		}
	}
	return 0
}
