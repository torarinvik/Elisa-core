package semantic

import (
	"fmt"
	"reflect"
	"strings"

	"elisacore/src/ast"
)

// One private body per helper and lexical handler selection. Capture values
// are ordinary leading parameters, never part of the specialization key.
type effectHelperPlan struct {
	templates map[string]*ast.FuncDecl
	clones    map[string]string
	used      map[*ast.FuncDecl][]ast.Decl
	counts    map[string]int
	current   *ast.FuncDecl
	locals    map[string]bool
	checking  bool
	generated []scopedDecl
	scopes    map[*ast.FuncDecl]scopedDecl
}

func helperIdent(call *ast.CallExpr) *ast.Ident {
	switch f := call.Func.(type) {
	case *ast.Ident:
		return f
	case *ast.SpecializeExpr:
		id, _ := f.Operand.(*ast.Ident)
		return id
	}
	return nil
}

// Only specialize helpers which actually depend on an abstract operation.
// Permission annotations alone do not imply an installed handler.
func (a *Analyzer) specializeEffectHelpers(file *ast.File, decls []scopedDecl) (*ast.File, []scopedDecl) {
	if len(a.staticInterfaces) == 0 {
		return nil, nil
	}
	plan := &effectHelperPlan{
		templates: map[string]*ast.FuncDecl{},
		clones:    map[string]string{},
		used:      map[*ast.FuncDecl][]ast.Decl{},
		scopes:    map[*ast.FuncDecl]scopedDecl{},
		counts:    map[string]int{},
	}
	callers := map[string][]*ast.FuncDecl{}
	var work []*ast.FuncDecl
	for _, s := range decls {
		fn, ok := s.Decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		plan.counts[joinQualifiedName(s.Namespace, fn.Name)]++
		effects := map[string]bool{}
		for _, ref := range fn.Permissions {
			if p := a.permissions[ref.Name]; p != nil && p.Abstract {
				effects[ref.Name] = true
			}
		}
		if len(effects) == 0 || (s.Namespace == "" && fn.Name == "main") {
			continue
		}
		plan.scopes[fn] = s
		syntax := newSpecializationSyntax()
		syntax.prepare(reflect.ValueOf(fn.Body))
		for _, node := range syntax.prepared {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				continue
			}
			if id := helperIdent(call); id != nil {
				a.withResolutionContext(s.Namespace, s.Usings, func() {
					for _, candidate := range a.visibleNameCandidates(id.Name) {
						callers[candidate] = append(callers[candidate], fn)
					}
				})
			}
			if field, ok := call.Func.(*ast.FieldExpr); ok {
				if owner, ok := field.Object.(*ast.Ident); ok && effects[owner.Name] {
					work = append(work, fn)
				}
			}
		}
	}
	for len(work) > 0 {
		fn := work[0]
		work = work[1:]
		name := joinQualifiedName(plan.scopes[fn].Namespace, fn.Name)
		if plan.counts[name] != 1 || plan.templates[name] != nil {
			continue
		}
		plan.templates[name] = fn
		work = append(work, callers[name]...)
	}
	if len(plan.templates) == 0 {
		return nil, nil
	}
	for i, s := range decls {
		fn, ok := s.Decl.(*ast.FuncDecl)
		if !ok || plan.templates[joinQualifiedName(s.Namespace, fn.Name)] != nil {
			continue
		}
		a.withResolutionContext(s.Namespace, s.Usings, func() {
			plan.current, plan.locals = fn, nil
			a.rewriteEffectTree(plan, reflect.ValueOf(fn.Body), effectRewriteContext{})
		})
		decls[i].effectsRewritten = true
	}
	plan.checkUnused(a, decls)
	if len(plan.generated) == 0 {
		return nil, nil
	}
	out := *file
	out.Decls = plan.replaceTemplates(file.Decls)
	var lowered []scopedDecl
	for _, s := range decls {
		if fn, ok := s.Decl.(*ast.FuncDecl); ok && plan.used[fn] != nil {
			continue
		}
		lowered = append(lowered, s)
	}
	return &out, append(lowered, plan.generated...)
}

func (p *effectHelperPlan) bind(a *Analyzer, call *ast.CallExpr, ctx effectRewriteContext) {
	id := helperIdent(call)
	if id == nil {
		return
	}
	var qualified string
	for _, candidate := range a.visibleNameCandidates(id.Name) {
		if p.counts[candidate] != 0 {
			qualified = candidate
			break
		}
	}
	fn := p.templates[qualified]
	if fn == nil {
		return
	}
	if p.locals == nil {
		p.locals = headerLocalBindingNames(p.current)
	}
	if p.locals[id.Name] {
		return
	}
	var selected []*effectRewriteContext
	var key strings.Builder
	key.WriteString(qualified)
	for _, ref := range fn.Permissions {
		if perm := a.permissions[ref.Name]; perm == nil || !perm.Abstract {
			continue
		}
		// An inner partial handler forwards missing operations outward.
		// Keep only layers contributing a new operation, so recursive
		// calls cannot grow an unbounded stack of identical selections.
		covered := map[string]bool{}
		var layers []*effectRewriteContext
		for c := &ctx; c != nil; c = c.parent {
			if !a.permissionRefMatchesHandler(ref, c.handler) {
				continue
			}
			contributes := false
			for op := range c.handler.MethodSymbols {
				if !covered[op] {
					covered[op] = true
					contributes = true
				}
			}
			if contributes {
				layers = append(layers, c)
			}
		}
		if len(layers) == 0 {
			a.errorf(call.Pos(), "helper %q requires an installed handler for %s", fn.Name, ref.Name)
			return
		}
		for i := len(layers) - 1; i >= 0; i-- {
			match := layers[i]
			if len(match.args) != len(match.handler.Decl.HandlerParams) {
				return
			}
			selected = append(selected, match)
			key.WriteByte(0)
			key.WriteString(match.handler.Name)
		}
	}
	name, known := p.clones[key.String()]
	if !known {
		name = fmt.Sprintf("__effect_helper$%d$%s", len(p.clones), fn.Name)
		// Publish before descending so mutually recursive calls share this body.
		p.clones[key.String()] = name
		p.instantiate(a, fn, name, selected)
	}
	id.Name = joinQualifiedName(p.scopes[fn].Namespace, name)
	var args []ast.Expr
	for _, c := range selected {
		args = append(args, c.args...)
	}
	if len(args) == 0 {
		return
	}
	if len(call.ArgNames) > 0 {
		call.ArgNames = append(make([]string, len(args)), call.ArgNames...)
	}
	if len(call.ArgShorthand) > 0 {
		call.ArgShorthand = append(make([]bool, len(args)), call.ArgShorthand...)
	}
	call.ArgItemOrder = nil
	call.Args = append(args, call.Args...)
}

func (p *effectHelperPlan) instantiate(a *Analyzer, fn *ast.FuncDecl, name string, selected []*effectRewriteContext) {
	syntax := newSpecializationSyntax()
	v := reflect.ValueOf(fn)
	syntax.prepare(v)
	// Inferred region binders mutate parameter type syntax. Never let an
	// inferred binder from the handler escape into its caller's signature.
	for _, c := range selected {
		syntax.prepare(reflect.ValueOf(c.handler.Decl.HandlerParams))
	}
	var ordered []*specializationSlice
	if err := syntax.validate(&ordered); err != nil {
		a.errorf(fn.Pos(), "cannot specialize effect helper: %v", err)
		return
	}
	clone := syntax.copy(v, ordered).Interface().(*ast.FuncDecl)
	clone.Name = name
	var params []ast.ParamDecl
	var ctx effectRewriteContext
	for _, c := range selected {
		parent := ctx
		ctx = effectRewriteContext{handler: c.handler, parent: &parent}
		captures := syntax.copy(reflect.ValueOf(c.handler.Decl.HandlerParams), ordered).Interface().([]ast.ParamDecl)
		for _, param := range captures {
			param.Name = a.nextHandlerCaptureName()
			params = append(params, param)
			ctx.args = append(ctx.args, &ast.Ident{Position: fn.Pos(), Name: param.Name})
		}
	}
	clone.Params = append(params, clone.Params...)
	s := p.scopes[fn]
	s.Decl, s.effectsRewritten = clone, true
	if !p.checking {
		p.used[fn] = append(p.used[fn], clone)
	} else if p.used[fn] == nil {
		// A non-nil empty replacement removes the abstract template
		// without emitting a body for the checker-only specialization.
		p.used[fn] = []ast.Decl{}
	}
	previous, locals := p.current, p.locals
	p.current, p.locals = clone, nil
	defer func() { p.current, p.locals = previous, locals }()
	p.generated = append(p.generated, s)
	a.withResolutionContext(s.Namespace, s.Usings, func() {
		a.rewriteEffectTree(p, reflect.ValueOf(clone.Body), ctx)
	})
}

// Keep emitted bodies in their original lexical module, including extensions
// and conditional declarations. Only the selected syntax nodes are replaced.
func (p *effectHelperPlan) replaceTemplates(decls []ast.Decl) []ast.Decl {
	var out []ast.Decl
	for _, d := range decls {
		switch n := d.(type) {
		case *ast.FuncDecl:
			if clones := p.used[n]; clones != nil {
				out = append(out, clones...)
				continue
			}
		case *ast.NamespaceDecl:
			copy := *n
			copy.Decls = p.replaceTemplates(n.Decls)
			d = &copy
		case *ast.StaticIfDecl:
			copy := *n
			copy.Then = p.replaceTemplates(n.Then)
			copy.Else = p.replaceTemplates(n.Else)
			copy.Elifs = append([]ast.StaticElifDecl(nil), n.Elifs...)
			for i, e := range n.Elifs {
				copy.Elifs[i].Body = p.replaceTemplates(e.Body)
			}
			d = &copy
		}
		out = append(out, d)
	}
	return out
}

// Check otherwise unreachable helpers against the declared operation types.
// These declarations exist only in the semantic pass. Neither the abstract
// signatures nor their callers are emitted or available to source code.
// Root calls have already been resolved, so a missing installation at an
// executable call site cannot be satisfied by this context.
func (p *effectHelperPlan) checkUnused(a *Analyzer, decls []scopedDecl) {
	p.checking = true
	abstract := map[string]*EffectHandler{}
	for _, s := range decls {
		fn, ok := s.Decl.(*ast.FuncDecl)
		if !ok || p.used[fn] != nil {
			continue
		}
		name := joinQualifiedName(s.Namespace, fn.Name)
		if p.templates[name] != fn {
			continue
		}
		var ctx effectRewriteContext
		for _, ref := range fn.Permissions {
			perm := a.permissions[ref.Name]
			if perm == nil || !perm.Abstract || perm.Effect == nil || len(perm.Effect.GenericParams) != 0 {
				continue
			}
			h := abstract[ref.Name]
			if h == nil {
				h = &EffectHandler{Name: "$abstract$" + ref.Name, EffectName: ref.Name, Decl: &ast.ImplDecl{HandlerEffect: &ast.NamedType{Name: ref.Name}}, MethodSymbols: map[string]string{}}
				for _, member := range perm.Effect.Members {
					op, ok := member.(*ast.ExternFuncDecl)
					if !ok {
						continue
					}
					signature := *op
					signature.Name = h.Name + "$" + op.Name
					h.MethodSymbols[op.Name] = signature.Name
					p.generated = append(p.generated, scopedDecl{Decl: &signature, Private: true})
				}
				abstract[ref.Name] = h
			}
			parent := ctx
			ctx = effectRewriteContext{handler: h, parent: &parent}
		}
		if ctx.handler == nil {
			continue
		}
		p.current, p.locals = fn, map[string]bool{}
		a.withResolutionContext(s.Namespace, s.Usings, func() {
			p.bind(a, &ast.CallExpr{Position: fn.Pos(), Func: &ast.Ident{Position: fn.Pos(), Name: name}}, ctx)
		})
	}
}
