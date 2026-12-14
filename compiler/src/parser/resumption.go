package parser

import "elisacore/src/ast"

// Split an explicitly delimited single suspension before binding names. The
// callback boundary is a real scope: only the named frame and the context
// lent by the consumer are in scope on both exits. Ordinary function checks
// enforce the reply, cleanup and result types and their effect requirements.
func (p *Parser) lowerResumption(fn *ast.FuncDecl) {
	for _, annotation := range fn.Annotations {
		if annotation.Name != "resumable" {
			continue
		}
		if len(fn.Annotations) != 1 || len(annotation.Args) != 0 || fn.Static || len(fn.GenericParams) != 0 || len(fn.Params) == 0 {
			p.errorAt(annotation.Position, "@resumable requires an ordinary function with a final context parameter")
			return
		}
		result, ok := fn.ReturnType.(*ast.GenericType)
		if !ok || (result.Name != "Suspension" && result.Name != "Resumption.Suspension") || len(result.Args) != 4 {
			p.errorAt(fn.Pos(), "@resumable requires Suspension[Frame, Reply, Answer, Context]")
			return
		}
		for i, statement := range fn.Body {
			reply, ok := statement.(*ast.VarDeclStmt)
			if !ok {
				continue
			}
			call, ok := reply.Value.(*ast.CallExpr)
			if !ok {
				continue
			}
			name, ok := call.Func.(*ast.Ident)
			if !ok || name.Name != "suspend" {
				continue
			}
			if i == 0 || i+1 == len(fn.Body) || reply.Type == nil || reply.Mutable || reply.Ghost || reply.Owner != nil || len(call.Args) != 1 || call.HasArgForward || (len(call.ArgNames) != 0 && call.ArgNames[0] != "") {
				p.errorAt(reply.Pos(), "expected an immutable typed reply = suspend(frame) followed by a continuation")
				return
			}
			frame, ok := call.Args[0].(*ast.Ident)
			cleanup, deferred := fn.Body[i-1].(*ast.DeferStmt)
			if !ok || !deferred || cleanup.Mode != ast.DeferModeBlock {
				p.errorAt(reply.Pos(), "suspend requires a named frame and an immediately preceding defer block")
				return
			}
			for _, prefix := range fn.Body[:i-1] {
				if _, other := prefix.(*ast.DeferStmt); other {
					p.errorAt(prefix.Pos(), "only one top-level deferred block can cross this suspension")
					return
				}
			}
			p.splitResumption(fn, result, i, reply, frame, cleanup)
			return
		}
		p.errorAt(fn.Pos(), "@resumable requires a top-level suspend(frame) reply binding")
		return
	}
}

func (p *Parser) splitResumption(fn *ast.FuncDecl, result *ast.GenericType, index int, reply *ast.VarDeclStmt, frame *ast.Ident, cleanup *ast.DeferStmt) {
	pos := reply.Pos()
	ident := func(name string) *ast.Ident { return &ast.Ident{Position: pos, Name: name} }
	context := fn.Params[len(fn.Params)-1]
	context.DefaultValue = nil
	saved := ast.ParamDecl{Position: frame.Pos(), Name: frame.Name, Type: result.Args[0]}
	response := ast.ParamDecl{Position: pos, Name: reply.Name, Type: reply.Type}
	// '$' cannot occur in a source identifier.
	unwind := &ast.FuncDecl{Position: cleanup.Pos(), Name: fn.Name + "$cancel", Params: []ast.ParamDecl{saved, context}, ReturnType: &ast.NamedType{Position: pos, Name: "void"}, Body: cleanup.Body}
	invoke := &ast.CallExpr{Position: pos, Func: ident(unwind.Name), Args: []ast.Expr{ident(frame.Name), ident(context.Name)}}
	onExit := &ast.DeferStmt{Position: cleanup.Pos(), Mode: ast.DeferModeBlock, Body: []ast.Stmt{&ast.ExprStmt{Position: pos, Expr: invoke}}}
	tail := append([]ast.Stmt{onExit}, fn.Body[index+1:]...)
	next := &ast.FuncDecl{Position: pos, Name: fn.Name + "$resume", Params: []ast.ParamDecl{saved, response, context}, ReturnType: result.Args[2], Body: tail}
	constructor := &ast.SpecializeExpr{Position: pos, Operand: ident("Resumption.suspended"), TypeArgs: result.Args}
	create := &ast.CallExpr{Position: pos, Func: constructor, Args: []ast.Expr{frame, ident(next.Name), ident(unwind.Name)}}
	fn.Body = append(fn.Body[:index-1:index-1], &ast.ReturnStmt{Position: pos, Value: create})
	fn.Annotations = nil
	for _, helper := range []*ast.FuncDecl{unwind, next} {
		helper.Body = p.maybeWrapFunctionBodyInAutoRegion(helper.Body, helper.Params, helper.Pos())
	}
	p.pendingDecls = append(p.pendingDecls, p.markDeclVisibility(unwind, "private"), p.markDeclVisibility(next, "private"))
}
