package semantic

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/parser"
)

// The functions generated for installation N of handler H. Those with a role only have a
// body that type checks; the backend gives them their meaning.
//
//	__effect_root__H__N         resumable: returns the helper's value
//	__effect_begin__H__N        allocates the delimiter and starts the root
//	__effect_start__H__N        begin, then drive
//	__effect_drive__H__N        run to the next operation and dispatch it, until the end
//	__effect_capture__H__N__I   a capture of the handler, kept in the delimiter
//	__effect_result__H__N       the helper's value; releases the delimiter
//	__effect_continue__H__N     drive, as the continuation calls it
//	__effect_region__H__N       the region of the installation's answers
//	__effect_undriven__H__N     the driver continuations get when the helper can fail
//	__effect_suspend__H__N__OP  an operation inside the helper: suspends it
//	__effect_argument__H__N__OP__I and __effect_reply__H__N__OP
//	__effect_run and __effect_cancel, shared by every installation
//
// When the helper can fail, the root, result, driver and start fail with its error set:
// the computation finishes with the error, which the start raises. Such an
// installation's clauses continue the computation from the driver only.
type resumableGenerator struct {
	analyzer     *Analyzer
	plan         *effectHelperPlan
	installation *resumableInstallation
}

const (
	effectRunName    = "__effect_run"
	effectCancelName = "__effect_cancel"
	effectStateName  = "state"
)

func stateParam(pos lexer.Pos) ast.ParamDecl {
	return ast.ParamDecl{Position: pos, Name: effectStateName, Type: &ast.NamedType{Position: pos, Name: "u64"}}
}

// parseGeneratedBody reads compiler-written statements, every node of which stands at
// pos. Names in expressions stand for syntax that has no spelling of its own.
func (a *Analyzer) parseGeneratedBody(pos lexer.Pos, body string, expressions map[string]ast.Expr) []ast.Stmt {
	const name = "<resumable-effect>"
	source := "def generated() -> void:\n    " + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n    ") + "\n"
	l := lexer.New(name, []byte(source))
	defer lexer.DropParitySource(name)
	tokens := l.Tokenize()
	for i := range tokens {
		tokens[i].Pos = pos
	}
	p := parser.New(tokens)
	file := p.ParseFile(pos.File)
	if len(l.Errors()) != 0 || len(p.Errors()) != 0 || len(file.Decls) != 1 {
		a.errorf(pos, "internal error: generated effect code does not parse: %v", p.Errors())
		return nil
	}
	statements := file.Decls[0].(*ast.FuncDecl).Body
	walkSyntax(reflect.ValueOf(statements), func(node any) {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return
		}
		if callee, ok := call.Func.(*ast.Ident); ok && expressions[callee.Name] != nil {
			call.Func = expressions[callee.Name]
		}
	})
	return statements
}

// forwarded is the argument list that hands every parameter on.
func forwarded(params []ast.ParamDecl) string {
	arguments := make([]string, len(params))
	for i, param := range params {
		arguments[i] = param.Name
		if !typeBorrows(param.Type) {
			arguments[i] = "move " + param.Name
		}
	}
	return strings.Join(arguments, ", ")
}

// define declares a generated function in the installation's module.
func (g *resumableGenerator) define(name string, params []ast.ParamDecl, result ast.TypeExpr, body string, expressions map[string]ast.Expr, role ast.Annotation) *ast.FuncDecl {
	scope := g.installation.module
	fn := &ast.FuncDecl{
		Position:    g.installation.position,
		Annotations: []ast.Annotation{role},
		Name:        name,
		Params:      copyTypeSyntax(params),
		ReturnType:  copyTypeSyntax(result),
		Body:        g.analyzer.parseGeneratedBody(g.installation.position, body, expressions),
	}
	owner := g.plan.current
	g.plan.beside[owner] = append(g.plan.beside[owner], fn)
	scope.Decl, scope.effectsRewritten, scope.Private = fn, true, false
	g.plan.generated = append(g.plan.generated, scope)
	return fn
}

// placeholder declares a function whose body only calls itself; the backend replaces it.
func (g *resumableGenerator) placeholder(name string, params []ast.ParamDecl, result ast.TypeExpr, role string, facts ...string) *ast.FuncDecl {
	body := name + "(" + forwarded(params) + ")"
	if !handlerReturnIsVoid(result) {
		body = "return " + body
	}
	return g.define(name, params, result, body, nil, effectRole(g.installation.position, role, facts...))
}

func (g *resumableGenerator) generated(name string, params []ast.ParamDecl, result ast.TypeExpr, body string, expressions map[string]ast.Expr) *ast.FuncDecl {
	return g.define(name, params, result, body, expressions, effectRole(g.installation.position, effectRoleGenerated))
}

func (g *resumableGenerator) symbol(name string) string {
	return joinQualifiedName(g.installation.module.Namespace, name)
}

// handlerTypes reads types written in the handler, for the installed effect.
func (g *resumableGenerator) handlerType(typ ast.TypeExpr) ast.TypeExpr {
	handler := g.installation.handler
	var qualified ast.TypeExpr
	g.analyzer.withResolutionContext(handler.Namespace, handler.Usings, func() {
		qualified = g.analyzer.qualifiedTypeExpr(typ, handler.typeVariables())
	})
	return substitutedTypeExpr(qualified, g.installation.bindings)
}

// resumableOperation is one operation clause as its installation sees it.
type resumableOperation struct {
	clause    *ast.FuncDecl
	name      string
	arguments []ast.ParamDecl
	sent      []ast.ParamDecl // the arguments under their source names
	reply     ast.TypeExpr
	resumable bool
}

// discards reports an operation that returns nothing.
func (o *resumableOperation) discards() bool {
	named, ok := o.reply.(*ast.NamedType)
	return handlerReturnIsVoid(o.reply) || ok && named.Name == "Effects.NoReply"
}

func (g *resumableGenerator) clauses() []resumableOperation {
	handler := g.installation.handler
	var operations []resumableOperation
	for _, member := range handler.Decl.Members {
		fn, ok := member.(*ast.FuncDecl)
		if !ok || handler.MethodSymbols[fn.Name] == "" {
			continue
		}
		operation := resumableOperation{clause: fn, name: fn.Name, reply: fn.ReturnType}
		params := fn.Params[len(handler.Decl.HandlerParams):]
		if continuation, resumable := clauseContinuation(fn); resumable {
			operation.resumable = true
			operation.reply = continuation.Args[0]
			params = params[:len(params)-1]
		}
		operation.reply = g.handlerType(operation.reply)
		for i, param := range params {
			param.Type = g.handlerType(param.Type)
			operation.sent = append(operation.sent, param)
			param.Name = fmt.Sprintf("argument_%d", i)
			param.DefaultValue = nil
			operation.arguments = append(operation.arguments, param)
		}
		operations = append(operations, operation)
	}
	return operations
}

// operations generates what an operation of the suspended helper and the driver exchange.
func (g *resumableGenerator) operations() {
	install, state := g.installation, stateParam(g.installation.position)
	for number, operation := range g.clauses() {
		if _, fallible := operation.reply.(*ast.ErrorUnionTypeExpr); fallible {
			g.analyzer.errorf(operation.clause.Pos(), "operation %q of resumable handler %q replies with a value or an error; reply with a plain value, or an enum that names the failure", operation.name, install.handler.Decl.HandlerName)
		}
		suspend := install.operationName("suspend", operation.name)
		result, discards := operation.reply, "discards=0"
		if operation.discards() {
			result, discards = nil, "discards=1"
		}
		g.placeholder(suspend, operation.arguments, result, "suspend", fmt.Sprintf("operation=%d", number+1))
		for i, argument := range operation.arguments {
			name := fmt.Sprintf("%s__%d", install.operationName("argument", operation.name), i)
			g.placeholder(name, []ast.ParamDecl{state}, argument.Type, "argument", "suspend="+g.symbol(suspend), fmt.Sprintf("index=%d", i))
		}
		params := []ast.ParamDecl{state}
		if !handlerReturnIsVoid(operation.reply) {
			params = append(params, ast.ParamDecl{Position: state.Position, Name: "reply", Type: operation.reply})
		}
		g.placeholder(install.operationName("reply", operation.name), params, nil, "reply", discards)
	}
}

// shared declares the functions every installation uses, once.
func (g *resumableGenerator) shared() {
	if g.plan.sharedEffects != nil {
		return
	}
	position := g.installation.position
	root := resumableGenerator{analyzer: g.analyzer, plan: g.plan, installation: &resumableInstallation{position: position}}
	current := g.plan.current
	g.plan.current = nil
	root.placeholder(effectRunName, []ast.ParamDecl{stateParam(position)}, &ast.NamedType{Position: position, Name: "u64"}, "run")
	root.placeholder(effectCancelName, []ast.ParamDecl{stateParam(position)}, nil, "cancel")
	g.plan.sharedEffects, g.plan.beside[nil] = g.plan.beside[nil], nil
	g.plan.current = current
}

// install generates everything around HELPER, the suspended helper of the installation.
func (g *resumableGenerator) install(helper *ast.FuncDecl, effect abstractEffect) {
	g.shared()
	a, install, position := g.analyzer, g.installation, g.installation.position
	captures := a.handlerCaptureParams(install.handler, effect)
	for i := range captures {
		captures[i].Name = fmt.Sprintf("capture_%d", i)
	}
	// What the computation is given, under its source names.
	var arguments, held []ast.ParamDecl
	var answer ast.TypeExpr
	scope := g.plan.scopes[helper]
	a.withResolutionContext(scope.Namespace, scope.Usings, func() {
		for i, param := range helper.Params {
			param.Type = a.qualifiedTypeExpr(param.Type, nil)
			held = append(held, param)
			param.Name = fmt.Sprintf("argument_%d", i)
			param.DefaultValue = nil
			arguments = append(arguments, param)
		}
		answer = a.qualifiedTypeExpr(helper.ReturnType, nil)
	})
	all := append(append([]ast.ParamDecl(nil), captures...), arguments...)
	state := []ast.ParamDecl{stateParam(position)}
	value, attempt := answer, ""
	union, fallible := answer.(*ast.ErrorUnionTypeExpr)
	if fallible {
		value, attempt = union.Value, "try "
	}

	root, begin := install.name("root"), install.name("begin")
	rootDecl := g.define(root, arguments, answer, "return "+attempt+"helper("+forwarded(arguments)+")",
		map[string]ast.Expr{"helper": &ast.Ident{Position: position, Name: joinQualifiedName(scope.Namespace, helper.Name)}},
		effectRole(position, effectRoleSuspended))
	discard := install.name("discard")
	g.placeholder(discard, []ast.ParamDecl{{Position: position, Name: "answer", Type: answer}}, &ast.NamedType{Position: position, Name: "u64"}, "unused")
	// The call of the root carries its effects and its answer's region to the installation.
	beginDecl := g.define(begin, all, &ast.NamedType{Position: position, Name: "u64"}, "return "+discard+"("+root+"("+forwarded(arguments)+"))", nil,
		effectRole(position, "begin", "root="+g.symbol(root), fmt.Sprintf("captures=%d", len(captures))))
	for i, capture := range captures {
		g.placeholder(fmt.Sprintf("%s__%d", install.name("capture"), i), state, capture.Type, "capture", "begin="+g.symbol(begin), fmt.Sprintf("index=%d", i))
	}
	result := g.placeholder(install.name("result"), state, answer, "result", "begin="+g.symbol(begin))
	if fallible {
		result.Body = a.parseGeneratedBody(position, "return try "+result.Name+"(state)", nil)
	}
	a.answerFrom(beginDecl, rootDecl)
	a.answerFrom(result, rootDecl)
	for _, operation := range g.clauses() {
		a.answerFrom(operation.clause, rootDecl)
		held = append(held, operation.sent...)
	}
	driver := install.name("drive")
	continuedBy := driver
	_, scalar := a.resolveType(value).(*BuiltinType)
	switch {
	case fallible:
		continuedBy = install.name("undriven")
		a.answerFrom(g.placeholder(continuedBy, state, value, "undriven"), rootDecl)
	case !scalar && a.namedTypes["Arena"] != nil:
		continuedBy = g.continuation(driver, begin, value)
	}
	g.generated(driver, state, answer, g.driverBody(captures, continuedBy, attempt, fallible), g.clauseCallees())
	g.generated(install.name("start"), all, answer, "return "+attempt+driver+"("+begin+"("+forwarded(all)+"))", nil)
	g.refuseEscapingBorrows(captures, held, value, rootDecl)
}

// continuation generates what a continuation drives when the answer may live in the
// installer's region. A function value has no hidden region parameter, so the region is
// the one that begin kept in the delimiter.
func (g *resumableGenerator) continuation(driver, begin string, answer ast.TypeExpr) string {
	install, position := g.installation, g.installation.position
	state := []ast.ParamDecl{stateParam(position)}
	arena := &ast.MutableType{Position: position, Elem: &ast.RefType{Position: position, Elem: &ast.NamedType{Position: position, Name: "Arena"}}}
	region, name := install.name("region"), install.name("continue")
	opened := g.placeholder(region, state, arena, "region", "begin="+g.symbol(begin))
	continued := g.define(name, state, answer, "answers: mutable Arena& = "+region+"(state)\nin answers:\n    return "+driver+"(state)", nil,
		effectRole(position, effectRoleContinued))
	for _, fn := range []*ast.FuncDecl{opened, continued} {
		walkSyntax(reflect.ValueOf(fn), func(node any) {
			if named, ok := node.(*ast.NamedType); ok && named.Name == "Arena" {
				named.Position = lexer.Pos{} // written by the compiler, where the type is allowed
			}
		})
	}
	return name
}

// continuesInInstallerRegion reports a function made by continuation, which names the
// region it answers in and so takes no hidden one.
func continuesInInstallerRegion(fn *ast.FuncDecl) bool {
	role := EffectRole(fn)
	return len(role) != 0 && role[0] == effectRoleContinued
}

func (g *resumableGenerator) clauseCallees() map[string]ast.Expr {
	callees := map[string]ast.Expr{}
	for operation := range g.installation.handler.MethodSymbols {
		callees["clause_"+operation] = g.installation.handler.clauseCallee(operation, g.installation.bindings, g.installation.position)
	}
	return callees
}

// driverBody runs the computation to its next operation and dispatches it, in a loop,
// until it finishes; then it reads the result.
func (g *resumableGenerator) driverBody(captures []ast.ParamDecl, continuedBy, attempt string, fallible bool) string {
	a, install := g.analyzer, g.installation
	var body strings.Builder
	fmt.Fprintf(&body, "while true:\n    operation: u64 = %s(state)\n    if operation == 0:\n        break\n", effectRunName)
	for number, operation := range g.clauses() {
		if fallible && clauseContinuesOutsideTail(operation.clause) {
			a.errorf(install.position, "resumable handler %q is installed around a helper that can fail, so its clauses may continue the computation only by `return Effects::resume(...)` or `return Effects::proceed(...)` in tail position, where the installation raises the failure; cancel, or answer, otherwise", install.handler.Decl.HandlerName)
		}
		var arguments []string
		for i := range captures {
			arguments = append(arguments, fmt.Sprintf("%s__%d(state)", install.name("capture"), i))
		}
		for i := range operation.arguments {
			arguments = append(arguments, fmt.Sprintf("%s__%d(state)", install.operationName("argument", operation.name), i))
		}
		reply := install.operationName("reply", operation.name)
		if operation.resumable {
			arguments = append(arguments, fmt.Sprintf("Effects::resumption(state, %s, %s, %s)", reply, continuedBy, effectCancelName))
		}
		clause := fmt.Sprintf("clause_%s(%s)", operation.name, strings.Join(arguments, ", "))
		fmt.Fprintf(&body, "    if operation == %d:\n", number+1)
		switch {
		case operation.resumable && EffectRole(operation.clause)[len(EffectRole(operation.clause))-1] == clauseResumesFromDriver:
			// Null when the clause delivered a reply in tail position.
			fmt.Fprintf(&body, "        if %s is answer:\n            return move answer\n        continue\n", clause)
		case operation.resumable:
			fmt.Fprintf(&body, "        return %s\n", clause)
		case operation.discards():
			fmt.Fprintf(&body, "        %s\n        %s(state)\n        continue\n", clause, reply)
		default:
			fmt.Fprintf(&body, "        %s(state, %s)\n        continue\n", reply, clause)
		}
	}
	fmt.Fprintf(&body, "return %s%s(state)\n", attempt, install.name("result"))
	return body.String()
}

// resumableAnswers is what the analysis knows about the answers of suspended helpers.
type resumableAnswers struct {
	// answerSources names the generated roots a function answers for.
	answerSources map[*ast.FuncDecl][]*ast.FuncDecl
	installations []checkedInstallation
}

// answerFrom records that fn answers for the computation of root. Neither a placeholder's
// body nor that of a clause that only resumes shows in which region the answer lives, so
// it is read from the root, which computes the answer.
func (a *Analyzer) answerFrom(fn, root *ast.FuncDecl) {
	if a.answerSources == nil {
		a.answerSources = map[*ast.FuncDecl][]*ast.FuncDecl{}
	}
	a.answerSources[fn] = append(a.answerSources[fn], root)
}

func (a *Analyzer) answersInCallerRegion(fn *ast.FuncDecl) bool {
	return slices.ContainsFunc(a.answerSources[fn], func(root *ast.FuncDecl) bool {
		return functionTypeIsRegionPolymorphic(a.funcTypeForRegionPoly(root))
	})
}

func functionTypeIsRegionPolymorphic(fn *FuncType) bool { return fn != nil && fn.RegionPolymorphic }
