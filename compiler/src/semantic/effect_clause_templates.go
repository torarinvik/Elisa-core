package semantic

import (
	"strings"

	"elisacore/src/ast"
)

// The parser already prepends the handler's own captures to its clauses.
// Give clauses with an abstract row their hidden name during dependency
// discovery, so they can use outer handlers just like ordinary helpers.
func (p *effectHelperPlan) collectClauseCandidates(a *Analyzer, decls []scopedDecl) {
	for _, s := range decls {
		impl, ok := s.Decl.(*ast.ImplDecl)
		if !ok || !impl.IsHandler {
			continue
		}
		handler := a.effectHandlers[joinQualifiedName(s.Namespace, impl.HandlerName)]
		if handler == nil || handler.Resumable {
			continue
		}
		a.withResolutionContext(s.Namespace, s.Usings, func() {
			for _, member := range impl.Members {
				fn, ok := member.(*ast.FuncDecl)
				if !ok || handler.MethodSymbols[fn.Name] == "" {
					continue
				}
				for _, ref := range fn.Permissions {
					if _, ok := a.abstractEffectRef(ref, nameSet(fn.TypeParams)); !ok {
						continue
					}
					if p.clauses == nil {
						p.clauseNames = make(map[string]string)
						p.lifted = make(map[*ast.ImplDecl][]ast.Decl)
						p.clauses = make(map[*ast.FuncDecl]*ast.FuncDecl)
					}
					template := *fn
					// The symbol already contains the handler namespace. A dot
					// in the helper's local name would create a fictitious owner.
					symbol := handler.MethodSymbols[fn.Name]
					template.Name = "$clause$" + strings.ReplaceAll(symbol, ".", "$")
					p.clauses[fn] = &template
					p.clauseNames[symbol] = joinQualifiedName(s.Namespace, template.Name)
					break
				}
			}
		})
	}
}

// Preserve declaration order, scope and visibility in both the semantic
// declaration list and the syntax tree used by code generation. A permission
// alone does not turn a clause into a template.
func (p *effectHelperPlan) withClauses(decls []scopedDecl, discovery bool) []scopedDecl {
	if len(p.clauses) == 0 {
		return decls
	}
	var out []scopedDecl
	for _, s := range decls {
		impl, ok := s.Decl.(*ast.ImplDecl)
		if !ok || !impl.IsHandler {
			out = append(out, s)
			continue
		}
		replacement := *impl
		replacement.Members = nil
		first := len(out)
		out = append(out, s)
		for _, member := range impl.Members {
			fn, _ := member.(*ast.FuncDecl)
			candidate := p.clauses[fn]
			if candidate == nil || (!discovery && p.templates[joinQualifiedName(s.Namespace, candidate.Name)] != candidate) {
				replacement.Members = append(replacement.Members, member)
				continue
			}
			method := s
			method.Decl = candidate
			out = append(out, method)
		}
		if !discovery && len(out) > first+1 {
			out[first].Decl = &replacement
			p.lifted[impl] = []ast.Decl{&replacement}
			for _, method := range out[first+1:] {
				p.lifted[impl] = append(p.lifted[impl], method.Decl)
			}
		}
	}
	return out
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

// Bind only the hidden calls introduced by operation resolution, never
// source-level identifiers that happen to resemble a clause name.
func (p *effectHelperPlan) bindClause(a *Analyzer, call *ast.CallExpr, ctx effectRewriteContext) {
	if id := helperIdent(call); id != nil {
		if name := p.clauseNames[id.Name]; name != "" && p.templates[name] != nil {
			id.Name = name
			p.bind(a, call, ctx)
		}
	}
}
