package semantic

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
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
//	__effect_region__H__N       the region the next answer is for
//	__effect_undriven__H__N     the driver continuations get when the helper can fail
//	__effect_suspend__H__N__OP  an operation inside the helper: suspends it
//	__effect_argument__H__N__OP__I and __effect_reply__H__N__OP
//	__effect_deliver__H__N__OP  the reply as it is, where reply copies it first
//	__effect_reads__H__N__OP    the region the reply is copied into
//	__effect_run, __effect_cancel and __effect_answers, shared by every installation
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
	// effectAnswersName makes the caller's region the one that an installation answers in.
	effectAnswersName = "__effect_answers"
	effectStateName   = "state"
)

func stateParam(pos lexer.Pos) ast.ParamDecl {
	return ast.ParamDecl{Position: pos, Name: effectStateName, Type: &ast.NamedType{Position: pos, Name: "u64"}}
}

// parseGeneratedBody reads compiler-written statements, every node of which stands at
// pos. Names in expressions stand for syntax that has no spelling of its own.
func (a *Analyzer) parseGeneratedBody(pos lexer.Pos, body string, expressions map[string]ast.Expr) []ast.Stmt {
	statements, err := parseGeneratedStatements(pos, body)
	if err != nil {
		a.errorf(pos, "internal error: generated effect code does not parse: %v", err)
		return nil
	}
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

// generatedArenaName stands for Arena while generated code is parsed: its tokens carry the
// position of the user's source, where the parser refuses the name itself.
const generatedArenaName = "__effect_arena"

func parseGeneratedStatements(pos lexer.Pos, body string) ([]ast.Stmt, error) {
	const name = "<resumable-effect>"
	body = strings.ReplaceAll(body, "mutable Arena&", "mutable "+generatedArenaName+"&")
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
		return nil, errors.New(strings.Join(p.Errors(), "; "))
	}
	statements := file.Decls[0].(*ast.FuncDecl).Body
	walkSyntax(reflect.ValueOf(statements), func(node any) {
		if named, ok := node.(*ast.NamedType); ok && named.Name == generatedArenaName {
			named.Name = "Arena"
		}
	})
	return statements, nil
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
// What owns storage is copied for whoever reads it, since its owner may end first: a reply
// into the region the operation was called in, an argument where the clause may keep it.
func (g *resumableGenerator) operations() {
	a := g.analyzer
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
		suspension := g.placeholder(suspend, operation.arguments, result, "suspend", fmt.Sprintf("operation=%d", number+1))
		for i, argument := range operation.arguments {
			name := fmt.Sprintf("%s__%d", install.operationName("argument", operation.name), i)
			g.placeholder(name, []ast.ParamDecl{state}, argument.Type, "argument", "suspend="+g.symbol(suspend), fmt.Sprintf("index=%d", i))
		}
		params := []ast.ParamDecl{state}
		if !handlerReturnIsVoid(operation.reply) {
			params = append(params, ast.ParamDecl{Position: state.Position, Name: "reply", Type: operation.reply})
		}
		reply := install.operationName("reply", operation.name)
		if operation.discards() || !g.needsCopy(operation.reply) {
			g.placeholder(reply, params, nil, "reply", discards)
			continue
		}
		a.answerInCallerRegion(suspension)
		reads, deliver := install.operationName("reads", operation.name), install.operationName("deliver", operation.name)
		g.compilerTypes(g.placeholder(reads, []ast.ParamDecl{state}, arenaRef(state.Position), "reads", "suspend="+g.symbol(suspend)))
		g.placeholder(deliver, params, nil, "reply", discards)
		g.compilerTypes(g.generated(reply, params, nil, "reads: mutable Arena& = "+reads+"(state)\nin reads:\n    "+deliver+"(state, clone(reply))", nil))
	}
}

// needsCopy reports a type whose values own storage, which a reader that may outlive the
// owner copies. It refuses one that has no copy.
func (g *resumableGenerator) needsCopy(typ ast.TypeExpr) bool {
	resolved := g.analyzer.resolveType(typ)
	if g.analyzer.holds(resolved, heldUncopied) {
		g.analyzer.errorf(g.installation.position, "a dict, a set or an enum owning storage cannot be sent to or kept from a suspended computation; send an array or a struct of arrays")
		return false
	}
	return g.analyzer.holds(resolved, heldStorage)
}

func arenaRef(position lexer.Pos) ast.TypeExpr {
	return &ast.MutableType{Position: position, Elem: &ast.RefType{Position: position, Elem: &ast.NamedType{Position: position, Name: "Arena"}}}
}

// compilerTypes lets a generated function name Arena, which only the compiler may.
func (g *resumableGenerator) compilerTypes(fn *ast.FuncDecl) {
	walkSyntax(reflect.ValueOf(fn), func(node any) {
		if named, ok := node.(*ast.NamedType); ok && named.Name == "Arena" {
			named.Position = lexer.Pos{}
		}
	})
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
	answers := root.placeholder(effectAnswersName, []ast.ParamDecl{stateParam(position)}, nil, "answers")
	g.analyzer.answerInCallerRegion(answers)
	g.plan.sharedEffects, g.plan.beside[nil] = g.plan.beside[nil], nil
	g.plan.placeAnswers(g.analyzer, position)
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
	// Where every clause resumes in tail position or cancels, only the driver that start
	// calls continues the computation. It is handed the captures that borrow, which a
	// suspended computation could not say the region of.
	var captured []Type
	var borrowed []ast.ParamDecl
	for _, capture := range captures {
		captured = append(captured, a.resolveType(capture.Type))
		if typeBorrows(capture.Type) {
			borrowed = append(borrowed, capture)
		}
	}
	a.installations = append(a.installations, checkedInstallation{handler: install.handler, captures: captured})
	state := []ast.ParamDecl{stateParam(position)}
	value, attempt := answer, ""
	union, fallible := answer.(*ast.ErrorUnionTypeExpr)
	if fallible {
		value, attempt = union.Value, "try "
	}
	answers := a.resolveType(value)
	escapes := g.mayEscape(captured, answers)
	_, scalar := answers.(*BuiltinType)
	kept := !scalar || slices.ContainsFunc(captured, func(capture Type) bool { return a.holds(capture, heldWritableBorrow) })
	g.operations()

	root, begin := install.name("root"), install.name("begin")
	given := forwarded(arguments)
	if escapes {
		given = g.copied(arguments)
	}
	rootDecl := g.define(root, arguments, answer, "return "+attempt+"helper("+given+")",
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
		if operation.resumable {
			held = append(held, ast.ParamDecl{Name: operation.name, Type: operation.reply})
		}
	}
	driver := install.name("drive")
	continuedBy, drivenHere := driver, !slices.ContainsFunc(g.clauses(), func(operation resumableOperation) bool { return clauseContinuesElsewhere(operation.clause) })
	driven, started := state, begin+"("+forwarded(all)+")"
	if drivenHere {
		driven = append(slices.Clone(state), borrowed...)
		for _, capture := range borrowed {
			started += ", " + capture.Name
		}
	}
	switch {
	case fallible || drivenHere:
		continuedBy = install.name("undriven")
		g.placeholder(continuedBy, state, value, "undriven")
	case a.namedTypes["Arena"] != nil:
		continuedBy = g.continuation(driver, begin, value)
	}
	driverDecl := g.define(driver, driven, answer, g.driverBody(captures, drivenHere, kept, continuedBy, attempt, fallible), g.clauseCallees(), effectRole(position, effectRoleDriver))
	startDecl := g.generated(install.name("start"), all, answer, "return "+attempt+driver+"("+started+")", nil)
	if a.holds(answers, heldStorage) {
		for _, fn := range []*ast.FuncDecl{beginDecl, rootDecl, result, driverDecl, startDecl} {
			a.answerInCallerRegion(fn)
		}
	}
	if escapes {
		g.refuseEscapingValues(captured, held)
	}
}

// copied is forwarded with a copy of each parameter that owns storage, for a computation
// that can outlive whoever calls it.
func (g *resumableGenerator) copied(params []ast.ParamDecl) string {
	arguments := make([]string, len(params))
	for i, param := range params {
		arguments[i] = forwarded(params[i : i+1])
		if g.needsCopy(param.Type) {
			arguments[i] = "clone(" + param.Name + ")"
		}
	}
	return strings.Join(arguments, ", ")
}

// continuation generates what a continuation drives. A function value has no hidden region
// parameter, so the answer's region is the one that `__effect_answers` kept in the
// delimiter for whoever continues the computation.
func (g *resumableGenerator) continuation(driver, begin string, answer ast.TypeExpr) string {
	install, position := g.installation, g.installation.position
	state := []ast.ParamDecl{stateParam(position)}
	region, name := install.name("region"), install.name("continue")
	opened := g.placeholder(region, state, arenaRef(position), "region", "begin="+g.symbol(begin))
	continued := g.define(name, state, answer, "answers: mutable Arena& = "+region+"(state)\nin answers:\n    return "+driver+"(state)", nil,
		effectRole(position, effectRoleContinued))
	g.compilerTypes(opened)
	g.compilerTypes(continued)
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
func (g *resumableGenerator) driverBody(captures []ast.ParamDecl, drivenHere, kept bool, continuedBy, attempt string, fallible bool) string {
	a, install := g.analyzer, g.installation
	// The captures a clause may store an argument in.
	var growing []ast.ParamDecl
	for _, capture := range captures {
		if reference, ok := a.resolveType(capture.Type).(*RefType); ok && drivenHere && a.holds(reference.Elem, heldStorage) {
			growing = append(growing, capture)
		}
	}
	var body strings.Builder
	fmt.Fprintf(&body, "while true:\n    operation: u64 = %s(state)\n    if operation == 0:\n        break\n", effectRunName)
	for number, operation := range g.clauses() {
		if fallible && clauseContinuesElsewhere(operation.clause) {
			a.errorf(install.position, "resumable handler %q is installed around a helper that can fail, so its clauses may continue the computation only by `return Effects::resume(...)` or `return Effects::proceed(...)` in tail position, where the installation raises the failure; cancel, or answer, otherwise", install.handler.Decl.HandlerName)
		}
		var arguments []string
		for i, capture := range captures {
			if drivenHere && typeBorrows(capture.Type) {
				arguments = append(arguments, capture.Name)
				continue
			}
			arguments = append(arguments, fmt.Sprintf("%s__%d(state)", install.name("capture"), i))
		}
		for i, argument := range operation.arguments {
			sent := fmt.Sprintf("%s__%d(state)", install.operationName("argument", operation.name), i)
			if kept && g.needsCopy(argument.Type) {
				sent = g.keptArgument(install.operationName("kept", operation.name)+"__"+strconv.Itoa(i), sent, argument.Type, growing)
			}
			arguments = append(arguments, sent)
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

// keptArgument copies an argument that its clause may keep: into the region of the
// answer, or into that of the captures it may be stored in, which then have to share one.
func (g *resumableGenerator) keptArgument(name, sent string, typ ast.TypeExpr, growing []ast.ParamDecl) string {
	if len(growing) == 0 {
		return "clone(" + sent + ")"
	}
	const region = "captured"
	params, call := []ast.ParamDecl{stateParam(g.installation.position)}, name+"("+effectStateName
	for _, capture := range copyTypeSyntax(growing) {
		call += ", " + capture.Name
		inRegion(capture.Type, region)
		params = append(params, capture)
	}
	typ = copyTypeSyntax(typ)
	inRegion(typ, region)
	copied := g.generated(name, params, typ, "in "+region+":\n    return clone("+sent+")", nil)
	copied.RegionParams = []string{region}
	return call + ")"
}

// inRegion says that the storage of a value or reference of type typ lives in region.
func inRegion(typ ast.TypeExpr, region string) {
	switch n := typ.(type) {
	case *ast.MutableType:
		inRegion(n.Elem, region)
	case *ast.OptionalTypeExpr:
		inRegion(n.Value, region)
	case *ast.RefType:
		n.Region = region
	case *ast.NamedType:
		n.Region = region
	case *ast.GenericType:
		n.Region = region
	case *ast.BuiltinTypeExpr:
		n.Region = region
	}
}

// resumableAnswers is what the analysis knows about the answers of suspended helpers.
type resumableAnswers struct {
	// answerSources names the generated roots a function answers for.
	answerSources map[*ast.FuncDecl][]*ast.FuncDecl
	// regionAnswers are functions that answer in their caller's region whatever their
	// bodies show.
	regionAnswers map[*ast.FuncDecl]bool
	installations []checkedInstallation
	// qualifiedTypes holds each type name that was resolved where it is written and then
	// carried into a generated function of another module.
	qualifiedTypes map[writtenName]bool
}

// writtenName is a name at its place in the source.
type writtenName struct {
	position lexer.Pos
	name     string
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

func (a *Analyzer) answerInCallerRegion(fn *ast.FuncDecl) {
	if a.regionAnswers == nil {
		a.regionAnswers = map[*ast.FuncDecl]bool{}
	}
	a.regionAnswers[fn] = true
}

func (a *Analyzer) answersInCallerRegion(fn *ast.FuncDecl) bool {
	return a.regionAnswers[fn] || slices.ContainsFunc(a.answerSources[fn], func(root *ast.FuncDecl) bool {
		return functionTypeIsRegionPolymorphic(a.funcTypeForRegionPoly(root))
	})
}

func functionTypeIsRegionPolymorphic(fn *FuncType) bool { return fn != nil && fn.RegionPolymorphic }
