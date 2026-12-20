package semantic

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/unparse"
)

// One private body per helper and lexical handler selection. Capture values
// are ordinary leading parameters, never part of the specialization key.
type effectHelperPlan struct {
	clauseNames      map[string]string
	clauses          map[*ast.FuncDecl]*ast.FuncDecl
	lifted           map[*ast.ImplDecl][]ast.Decl
	templates        map[string]*ast.FuncDecl
	dynamicTemplates map[string]*ast.FuncDecl
	clones           map[string]string
	used             map[*ast.FuncDecl][]ast.Decl
	counts           map[string]int
	current          *ast.FuncDecl
	scope            scopedDecl
	locals           map[string]bool
	checking         bool
	generated        []scopedDecl
	scopes           map[*ast.FuncDecl]scopedDecl
	effects          map[*ast.FuncDecl][]abstractEffect
	bodies           map[string]*ast.FuncDecl
	// beside holds the functions generated for the resumable installations of a function.
	beside map[*ast.FuncDecl][]ast.Decl
	// sharedEffects are the generated functions that every installation uses.
	sharedEffects []ast.Decl
	// continuing are the library's functions that run a computation on.
	continuing      []scopedDecl
	installations   int
	refusedCaptures map[*EffectHandler]bool
}

// boundEffect is an installation which handles an effect that a helper declares. The
// effect's type arguments are the ones the specialized helper performs it with.
type boundEffect struct {
	context *effectRewriteContext
	effect  abstractEffect
}

// Only specialize helpers which actually depend on an abstract operation.
// Permission annotations alone do not imply an installed handler.
func (a *Analyzer) specializeEffectHelpers(file *ast.File, decls []scopedDecl) (*ast.File, []scopedDecl) {
	if len(a.staticInterfaces) == 0 {
		return nil, nil
	}
	plan := &effectHelperPlan{
		templates:        map[string]*ast.FuncDecl{},
		dynamicTemplates: map[string]*ast.FuncDecl{},
		clones:           map[string]string{},
		used:             map[*ast.FuncDecl][]ast.Decl{},
		scopes:           map[*ast.FuncDecl]scopedDecl{},
		counts:           map[string]int{},
		effects:          map[*ast.FuncDecl][]abstractEffect{},
		bodies:           map[string]*ast.FuncDecl{},
		beside:           map[*ast.FuncDecl][]ast.Decl{},
	}
	plan.collectClauseCandidates(a, decls)
	callers := map[string][]*ast.FuncDecl{}
	var work []*ast.FuncDecl
	for _, s := range plan.withClauses(decls, true) {
		fn, ok := s.Decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		plan.counts[joinQualifiedName(s.Namespace, fn.Name)]++
		if s.Namespace == "Effects" && (fn.Name == "resume" || fn.Name == "proceed") {
			plan.continuing = append(plan.continuing, s)
		}
		performed := map[string]bool{}
		a.withResolutionContext(s.Namespace, s.Usings, func() {
			for _, ref := range fn.Permissions {
				if effect, ok := a.abstractEffectRef(ref, nameSet(fn.TypeParams)); ok {
					plan.effects[fn] = append(plan.effects[fn], effect)
					performed[effect.name] = true
				}
			}
		})
		if len(performed) == 0 || (s.Namespace == "" && fn.Name == "main") {
			continue
		}
		plan.scopes[fn] = s
		if slices.ContainsFunc(fn.Params, func(parameter ast.ParamDecl) bool {
			return dynamicProtocolParameterType(parameter.Type)
		}) {
			plan.dynamicTemplates[joinQualifiedName(s.Namespace, fn.Name)] = fn
		}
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
				if owner, _, ok := effectOperationOwner(field.Object); ok {
					a.withResolutionContext(s.Namespace, s.Usings, func() {
						if _, name, ok := a.lookupVisiblePermission(owner); ok && performed[name] {
							work = append(work, fn)
						}
					})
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
	if len(plan.templates) == 0 && len(plan.dynamicTemplates) == 0 {
		return nil, nil
	}
	decls = plan.withClauses(decls, false)
	rewrite := func(s scopedDecl, fn *ast.FuncDecl) {
		a.withResolutionContext(s.Namespace, s.Usings, func() {
			plan.current, plan.locals, plan.scope = fn, nil, s
			a.rewriteEffectTree(plan, reflect.ValueOf(fn.Body), effectRewriteContext{})
		})
	}
	for i, s := range decls {
		switch decl := s.Decl.(type) {
		case *ast.FuncDecl:
			if plan.templates[joinQualifiedName(s.Namespace, decl.Name)] != nil {
				continue
			}
			rewrite(s, decl)
		case *ast.ImplDecl:
			if !decl.IsHandler {
				continue
			}
			// Handler methods can install their own handlers. Resolve helpers in
			// the declaring namespace, independently of each installation site.
			for _, member := range decl.Members {
				if fn, ok := member.(*ast.FuncDecl); ok {
					rewrite(s, fn)
				}
			}
		default:
			continue
		}
		decls[i].effectsRewritten = true
	}
	plan.checkUnused(a, decls)
	if len(plan.generated) == 0 {
		return nil, nil
	}
	out := *file
	out.Decls = append(plan.replaceTemplates(file.Decls), plan.sharedEffects...)
	var lowered []scopedDecl
	for _, s := range decls {
		if fn, ok := s.Decl.(*ast.FuncDecl); ok && plan.used[fn] != nil {
			continue
		}
		lowered = append(lowered, s)
	}
	return &out, append(lowered, plan.generated...)
}

// bind points a call of an effect helper at the helper's body for the installations in
// CTX and returns that body, or nil when the callee is not such a helper.
func (p *effectHelperPlan) bind(a *Analyzer, call *ast.CallExpr, ctx effectRewriteContext) *ast.FuncDecl {
	id := helperIdent(call)
	if id == nil {
		return nil
	}
	var qualified string
	for _, candidate := range a.visibleNameCandidates(id.Name) {
		if p.counts[candidate] != 0 {
			qualified = candidate
			break
		}
	}
	fn := p.templates[qualified]
	if fn == nil && ctx.suspends() && p.counts[qualified] == 1 {
		fn = p.dynamicTemplates[qualified]
	}
	if fn == nil {
		return nil
	}
	if p.locals == nil {
		p.locals = headerLocalBindingNames(p.current)
	}
	if p.locals[id.Name] {
		return nil
	}
	variables := nameSet(fn.TypeParams)
	bound := map[string]ast.TypeExpr{}
	if specialized, ok := call.Func.(*ast.SpecializeExpr); ok && len(specialized.TypeArgs) == len(fn.TypeParams) {
		for i, arg := range a.qualifiedTypeArgs(specialized.TypeArgs, nil) {
			bound[fn.TypeParams[i]] = arg
		}
	}
	var selected []boundEffect
	var key strings.Builder
	key.WriteString(qualified)
	for _, effect := range p.effects[fn] {
		layers := handlerLayers(&ctx, effect, variables, bound)
		if len(layers) == 0 {
			a.errorf(call.Pos(), "helper %q requires an installed handler for %s", fn.Name, effect.name)
			return nil
		}
		for i := len(layers) - 1; i >= 0; i-- {
			match := layers[i]
			if match.installation == nil && len(match.args) != len(match.handler.Decl.HandlerParams) {
				return nil
			}
			selected = append(selected, boundEffect{context: match, effect: effect})
			key.WriteByte(0)
			key.WriteString(match.layerKey())
		}
	}
	bound, ok := p.helperTypeArguments(a, call, fn, selected, bound)
	if !ok {
		return nil
	}
	for _, name := range fn.TypeParams {
		if actual := bound[name]; actual != nil {
			key.WriteByte(1)
			key.WriteString(unparse.FormatType(actual))
		}
	}
	name, known := p.clones[key.String()]
	if !known {
		name = fmt.Sprintf("__effect_helper$%d$%s", len(p.clones), fn.Name)
		// Publish before descending so mutually recursive calls share this body.
		p.clones[key.String()] = name
		p.instantiate(a, fn, name, selected, bound)
	}
	id.Name = joinQualifiedName(p.scopes[fn].Namespace, name)
	if len(bound) != 0 {
		call.Func = id
	}
	var args []ast.Expr
	for _, c := range selected {
		if c.context.installation == nil {
			c.context.recordInheritedCall(call.Func)
			args = append(args, c.context.args...)
		}
	}
	prependCallArgs(call, args)
	return p.bodies[name]
}

// handlerLayers lists the installations that answer effect, innermost first.
//
// An inner partial handler forwards missing operations outward. Keep only layers
// contributing a new operation, so recursive calls cannot grow an unbounded stack of
// identical selections.
func handlerLayers(ctx *effectRewriteContext, effect abstractEffect, variables map[string]bool, bound map[string]ast.TypeExpr) []*effectRewriteContext {
	covered := map[string]bool{}
	var layers []*effectRewriteContext
	for c := ctx; c != nil; c = c.parent {
		if c.handler == nil || c.effect.name != effect.name {
			continue
		}
		trial := maps.Clone(bound)
		if !matchTypeArgs(effect.args, c.effect.args, variables, trial) {
			continue
		}
		maps.Copy(bound, trial)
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
	return layers
}

// helperTypeArguments decides whether a generic helper's body is copied for its type
// arguments. It is when a handler's types depend on them: a helper then performs the
// handled instance of the effect and no other.
func (p *effectHelperPlan) helperTypeArguments(a *Analyzer, call *ast.CallExpr, fn *ast.FuncDecl, selected []boundEffect, bound map[string]ast.TypeExpr) (map[string]ast.TypeExpr, bool) {
	if len(fn.TypeParams) == 0 {
		return nil, true
	}
	suspended, generic := false, false
	for _, c := range selected {
		suspended = suspended || c.context.installation != nil
		generic = generic || len(c.effect.args) != 0
	}
	if !suspended && !generic {
		return nil, true
	}
	callerVariables := map[string]bool{}
	if p.current != nil {
		callerVariables = nameSet(p.current.TypeParams)
	}
	for _, name := range fn.TypeParams {
		actual := bound[name]
		if actual != nil && !mentionsTypeVariable(actual, callerVariables) {
			continue
		}
		if suspended {
			a.errorf(call.Pos(), "type parameter %q of helper %q is not known where its resumable handler is installed; write the helper's type arguments", name, fn.Name)
			return nil, false
		}
		return nil, true
	}
	return bound, true
}

func prependCallArgs(call *ast.CallExpr, args []ast.Expr) {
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

func (p *effectHelperPlan) instantiate(a *Analyzer, fn *ast.FuncDecl, name string, selected []boundEffect, bound map[string]ast.TypeExpr) {
	syntax := newSpecializationSyntax()
	v := reflect.ValueOf(fn)
	syntax.prepare(v)
	var ordered []*specializationSlice
	if err := syntax.validate(&ordered); err != nil {
		a.errorf(fn.Pos(), "cannot specialize effect helper: %v", err)
		return
	}
	clone := syntax.copy(v, ordered).Interface().(*ast.FuncDecl)
	clone.Name = name
	if len(bound) != 0 {
		substituteTypeVariables(reflect.ValueOf(clone), bound)
		clone.TypeParams = nil
		clone.GenericParams = slices.DeleteFunc(slices.Clone(clone.GenericParams), func(param ast.GenericParam) bool {
			return bound[param.Name] != nil
		})
	}
	var params []ast.ParamDecl
	var callbacks map[string]string
	var ctx effectRewriteContext
	for _, c := range selected {
		parent := ctx
		effect := abstractEffect{name: c.effect.name}
		for _, arg := range c.effect.args {
			effect.args = append(effect.args, substitutedTypeExpr(arg, bound))
		}
		ctx = effectRewriteContext{handler: c.context.handler, parent: &parent, effect: effect, installation: c.context.installation, inherited: true}
		if ctx.installation != nil {
			// The driver keeps the captures; the suspended helper does not need them.
			if callbacks == nil {
				callbacks = make(map[string]string)
			}
			for operation := range c.context.handler.MethodSymbols {
				callbacks[dynamicEffectArgument(effect, operation)] = ctx.installation.suspension(operation)
			}
			continue
		}
		for _, param := range a.handlerCaptureParams(c.context.handler, effect) {
			param.Name = a.nextHandlerCaptureName()
			params = append(params, param)
			ctx.args = append(ctx.args, &ast.Ident{Position: fn.Pos(), Name: param.Name})
		}
	}
	clone.Params = append(params, clone.Params...)
	if !p.checking {
		a.withResolutionContext(p.scopes[fn].Namespace, p.scopes[fn].Usings, func() {
			a.dischargeEffects(clone, p.effects[fn])
		})
	}
	if ctx.suspends() {
		facts := []string{suspendedHelper}
		for _, name := range slices.Sorted(maps.Keys(callbacks)) {
			facts = append(facts, resumableProtocolCallbackFact+name+"="+callbacks[name])
		}
		clone.Annotations = append(clone.Annotations, effectRole(fn.Pos(), effectRoleSuspended, facts...))
	}
	s := p.scopes[fn]
	s.Decl, s.effectsRewritten = clone, true
	p.bodies[name] = clone
	p.scopes[clone] = s
	if !p.checking {
		if p.templates[joinQualifiedName(s.Namespace, fn.Name)] == nil {
			// Ordinary calls can still supply synchronous callbacks to the source body.
			p.beside[fn] = append(p.beside[fn], clone)
		} else {
			p.used[fn] = append(p.used[fn], clone)
		}
	} else if p.used[fn] == nil {
		// A non-nil empty replacement removes the abstract template
		// without emitting a body for the checker-only specialization.
		p.used[fn] = []ast.Decl{}
	}
	previous, locals, scope := p.current, p.locals, p.scope
	p.current, p.locals, p.scope = clone, nil, s
	defer func() { p.current, p.locals, p.scope = previous, locals, scope }()
	p.generated = append(p.generated, s)
	a.withResolutionContext(s.Namespace, s.Usings, func() {
		a.rewriteEffectTree(p, reflect.ValueOf(clone.Body), ctx)
	})
	if ctx.suspends() {
		p.refuseDeferredSuspension(a, clone)
	}
}

// dischargeEffects removes from a specialized helper's row the effects that its copy of the
// handlers answers. What a realization names after `via` is still required.
func (a *Analyzer) dischargeEffects(helper *ast.FuncDecl, answered []abstractEffect) {
	var left []ast.PermissionRef
	for _, ref := range helper.Permissions {
		effect, ok := a.abstractEffectRef(ref, nil)
		if ok && slices.ContainsFunc(answered, func(answer abstractEffect) bool { return answer.name == effect.name }) {
			left = append(left, ref.Via...)
			continue
		}
		left = append(left, ref)
	}
	helper.Permissions = left
}

// Keep emitted bodies in their original lexical module, including extensions
// and conditional declarations. Only the selected syntax nodes are replaced.
func (p *effectHelperPlan) replaceTemplates(decls []ast.Decl) []ast.Decl {
	var out []ast.Decl
	for _, d := range decls {
		switch n := d.(type) {
		case *ast.ImplDecl:
			if lifted := p.lifted[n]; lifted != nil {
				out = append(out, p.replaceTemplates(lifted)...)
				continue
			}
		case *ast.FuncDecl:
			if clones := p.used[n]; clones != nil {
				for _, clone := range clones {
					out = append(append(out, clone), p.beside[clone.(*ast.FuncDecl)]...)
				}
				continue
			}
			out = append(append(out, d), p.beside[n]...)
			continue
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
		for _, effect := range p.effects[fn] {
			perm := a.permissions[effect.name]
			if perm == nil || perm.Effect == nil || len(perm.Effect.GenericParams) != 0 {
				continue
			}
			h := abstract[effect.name]
			if h == nil {
				// The signature lives at the root. A dot in its generated name
				// would give it a fictitious module owner during visibility checks.
				symbol := "$abstract$" + strings.ReplaceAll(effect.name, ".", "$")
				h = &EffectHandler{Name: symbol, EffectName: effect.name, Decl: &ast.ImplDecl{HandlerEffect: &ast.NamedType{Name: effect.name}}, MethodSymbols: map[string]string{}}
				for _, member := range perm.Effect.Members {
					op, ok := member.(*ast.ExternFuncDecl)
					if !ok {
						continue
					}
					signature := a.abstractOperationSignature(effect.name, op)
					signature.Name = h.Name + "$" + op.Name
					h.MethodSymbols[op.Name] = signature.Name
					p.generated = append(p.generated, scopedDecl{Decl: &signature, Private: true})
				}
				abstract[effect.name] = h
			}
			parent := ctx
			ctx = effectRewriteContext{handler: h, parent: &parent, effect: effect}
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

// placeAnswers has a continued computation answer in the region of whoever continues it.
// The installation's own region may be gone by then.
func (p *effectHelperPlan) placeAnswers(a *Analyzer, position lexer.Pos) {
	for _, scoped := range p.continuing {
		fn := scoped.Decl.(*ast.FuncDecl)
		clone := copyTypeSyntax(fn)
		last := len(clone.Body) - 1
		clone.Body = slices.Insert(slices.Clone(clone.Body), last, a.parseGeneratedBody(position, effectAnswersName+"(record.state)", nil)...)
		a.answerInCallerRegion(clone)
		p.used[fn] = []ast.Decl{clone}
		scoped.Decl = clone
		p.generated = append(p.generated, scoped)
	}
}

// handlerOfClause finds the handler whose operation clause has the given symbol. What
// comes before the last dot of such a symbol is not the handler's module.
func (a *Analyzer) handlerOfClause(symbol string) *EffectHandler {
	if !strings.HasPrefix(symbol, "__handler__") {
		return nil
	}
	for _, handler := range a.effectHandlers {
		for _, clause := range handler.MethodSymbols {
			if clause == symbol {
				return handler
			}
		}
	}
	return nil
}

// A helper is checked outside the lexical installation that specialized it.
// Preserve that installation's grants on the generated callee alone, never
// on the arguments or other expressions in the helper body.
func (c *effectRewriteContext) recordInheritedCall(callee ast.Expr) {
	if !c.inherited {
		return
	}
	if c.handler.inheritedCalls == nil {
		c.handler.inheritedCalls = make(map[ast.Expr]bool)
	}
	c.handler.inheritedCalls[callee] = true
}

func (a *Analyzer) inheritedCallGrants(fnExpr ast.Expr, fnType *FuncType, granted map[string]bool) map[string]bool {
	if len(a.effectHandlers) == 0 {
		return granted
	}
	if strings.HasPrefix(fnType.Name, "__handler__") || strings.Contains(fnType.Name, "__effect_helper$") {
		for _, handler := range a.effectHandlers {
			if handler.inheritedCalls[fnExpr] {
				granted = a.extendGrantedPermissionRefs(granted, handler.ConcreteRefs)
			}
		}
	}
	return granted
}
