package semantic

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/unparse"
)

// A handler whose operation clauses take a final `Effects::Resume[Reply, Answer]`
// receives, at each operation, the rest of the handled computation as a one-shot
// continuation. Such an installation
//
//	can E with H(captures):
//	    return helper(arguments)
//
// keeps its block and returns `__effect_start__H__N(captures, arguments)`. The functions
// generated for it (effect_resumable_generation.go) are ordinary declarations; those
// with an EffectRoleAnnotation are completed by the backend.

// EffectRoleAnnotation marks a function the resumable lowering completes. Its first
// argument is the function's role, the others are `key=value` facts about it. No source
// annotation can be spelled like this.
const EffectRoleAnnotation = "elisa.effect"

func effectRole(pos lexer.Pos, role string, facts ...string) ast.Annotation {
	return ast.Annotation{Position: pos, Name: EffectRoleAnnotation, Args: append([]string{role}, facts...)}
}

// EffectRole returns the role and facts of a function marked for the resumable lowering.
func EffectRole(fn *ast.FuncDecl) []string {
	if fn == nil {
		return nil
	}
	for _, annotation := range fn.Annotations {
		if annotation.Name == EffectRoleAnnotation {
			return annotation.Args
		}
	}
	return nil
}

// The roles the semantic pass itself reads.
const (
	effectRoleClause    = "clause"     // an operation clause that takes the continuation
	effectRoleGenerated = "generated"  // ordinary code written by the compiler
	effectRoleSuspended = "resumable"  // a function that can be suspended
	effectRoleDriver    = "dispatches" // the loop that hands each operation to its clause
	effectRoleContinued = "continue"   // the driver as a continuation calls it
)

const (
	clauseResumesFromDriver = "driver"
	// suspendedHelper tells a helper written in the source from the generated root.
	suspendedHelper = "helper"
	// suspensionPrefix starts the names that suspension returns.
	suspensionPrefix = "__effect_suspend__"
)

// resumableInstallation is one installation of a resumable handler.
type resumableInstallation struct {
	handler *EffectHandler
	number  int
	// module is where the installing function is declared, and the generated ones are.
	module scopedDecl
	// bindings are the type arguments of a generic handler.
	bindings map[string]ast.TypeExpr
	position lexer.Pos
}

func (i *resumableInstallation) name(part string) string {
	return fmt.Sprintf("__effect_%s__%s__%d", part, i.handler.Decl.HandlerName, i.number)
}

func (i *resumableInstallation) operationName(part, operation string) string {
	return i.name(part) + "__" + operation
}

// suspension is the function that an operation inside the suspended helper calls.
func (i *resumableInstallation) suspension(operation string) string {
	return joinQualifiedName(i.module.Namespace, i.operationName("suspend", operation))
}

func typeNamesResume(typ ast.TypeExpr) (*ast.GenericType, bool) {
	generic, ok := typ.(*ast.GenericType)
	if !ok || generic == nil || len(generic.Args) != 2 {
		return nil, false
	}
	return generic, generic.Name == "Resume" || strings.HasSuffix(generic.Name, ".Resume")
}

// ResumeTypeArgs gives `Resume[void, Answer]`, wherever it is written, its meaning
// `Resume[NoReply, Answer]`. lookup finds a type by its qualified name.
func ResumeTypeArgs(name string, args []Type, lookup func(string) (Type, bool)) []Type {
	if name == "Effects.Resume" && len(args) == 2 && isVoidType(args[0]) {
		if noReply, ok := lookup("Effects.NoReply"); ok {
			return []Type{noReply, args[1]}
		}
	}
	return args
}

func clauseContinuation(fn *ast.FuncDecl) (*ast.GenericType, bool) {
	if fn == nil || len(fn.Params) == 0 {
		return nil, false
	}
	return typeNamesResume(fn.Params[len(fn.Params)-1].Type)
}

// lowerResumableClauses prepares the clauses that take a continuation. An operation
// that returns nothing is continued with an `Effects::NoReply`, and a clause that
// continues the computation in tail position leaves that to the installation's driver.
func (a *Analyzer) lowerResumableHandlers() {
	for _, handler := range a.effectHandlers {
		a.withResolutionContext(handler.Namespace, handler.Usings, func() {
			a.withGenericParams(handler.Decl.GenericParams, nil, func() { a.lowerResumableClauses(handler) })
		})
	}
}

func (a *Analyzer) lowerResumableClauses(handler *EffectHandler) {
	for _, member := range handler.Decl.Members {
		fn, ok := member.(*ast.FuncDecl)
		if !ok {
			continue
		}
		continuation, ok := clauseContinuation(fn)
		if !ok {
			continue
		}
		handler.Resumable = true
		if EffectRole(fn) != nil {
			continue // Already lowered by an earlier analysis of the same syntax.
		}
		if handlerReturnIsVoid(continuation.Args[0]) {
			replaced := *continuation
			replaced.Args = []ast.TypeExpr{&ast.NamedType{Position: continuation.Position, Name: "Effects.NoReply", Spelling: "Effects::NoReply"}, continuation.Args[1]}
			fn.Params = slices.Clone(fn.Params)
			fn.Params[len(fn.Params)-1].Type = &replaced
		}
		if !a.clauseResumesFromDriverLoop(fn) {
			fn.Annotations = append(slices.Clone(fn.Annotations), effectRole(fn.Pos(), effectRoleClause))
			continue
		}
		fn.Annotations = append(slices.Clone(fn.Annotations), effectRole(fn.Pos(), effectRoleClause, clauseResumesFromDriver))
		declared := fn.ReturnType
		fn.ReturnType = &ast.OptionalTypeExpr{Position: fn.ReturnType.Pos(), Value: fn.ReturnType}
		walkSyntax(reflect.ValueOf(fn.Body), func(node any) {
			if statement, ok := node.(*ast.ReturnStmt); ok {
				deliverReplyOnly(statement.Value)
			}
		})
		bindAnswers(reflect.ValueOf(&fn.Body), declared)
	}
}

// A clause that resumes in tail position, as `return Effects::proceed(move rest)`, would
// continue the rest from inside itself: every item of a generator would nest one more
// clause and driver on the stack, and a long one would overflow it. Such a clause
// instead returns `Answer?`. Its tail resumes become `Effects::tail_resume` and
// `Effects::tail_proceed`, which only deliver the reply and answer null, and the driver
// continues the rest in a loop. The clause's own storage is released before the rest
// runs, so a clause keeps nested resumption when its reply can hold a borrow or when
// deferred code or an `ensure` must see the rest finish.
func (a *Analyzer) clauseResumesFromDriverLoop(fn *ast.FuncDecl) bool {
	continuation, ok := clauseContinuation(fn)
	if !ok || handlerReturnIsVoid(fn.ReturnType) || len(fn.EnsureValues) != 0 {
		return false
	}
	suppressed := a.suppressDiagnostics
	a.suppressDiagnostics = true // The clause's own analysis reports a type that does not resolve.
	waits := a.holds(a.resolveType(continuation.Args[0]), heldBorrow)
	a.suppressDiagnostics = suppressed
	walkSyntax(reflect.ValueOf(fn.Body), func(node any) {
		switch node.(type) {
		case *ast.DeferStmt:
			waits = true
		}
	})
	return !waits
}

// deliverReplyOnly turns `Effects::resume(...)` into `Effects::tail_resume(...)` and
// `Effects::proceed(...)` into `Effects::tail_proceed(...)`.
func deliverReplyOnly(value ast.Expr) {
	if callee := continuingCallee(value); callee != nil {
		callee.Name = strings.Replace(callee.Name, "Effects.", "Effects.tail_", 1)
	}
}

// clauseAnswerName is the name diagnostics give the answer of a clause.
const clauseAnswerName = "clause answer"

// bindAnswers gives every other value that a clause in that form returns the type the
// clause was declared with, by way of a local. A null that is the clause's answer is then
// a present one, unlike the null of a delivered reply, and a null that the declared type
// does not have is refused.
func bindAnswers(value reflect.Value, declared ast.TypeExpr) {
	switch value.Kind() {
	case reflect.Interface:
		if !value.IsNil() {
			bindAnswers(value.Elem(), declared)
		}
	case reflect.Pointer:
		if _, lambda := value.Interface().(*ast.LambdaExpr); !value.IsNil() && !lambda {
			bindAnswers(value.Elem(), declared)
		}
	case reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			bindAnswers(value.Index(i), declared)
		}
		if statements, ok := value.Interface().([]ast.Stmt); ok && len(statements) != 0 {
			value.Set(reflect.ValueOf(withBoundAnswers(statements, declared)))
		}
	case reflect.Struct:
		for _, i := range syntaxWalkFields(value.Type()) {
			if field := value.Field(i); field.CanSet() {
				bindAnswers(field, declared)
			}
		}
	}
}

func withBoundAnswers(statements []ast.Stmt, declared ast.TypeExpr) []ast.Stmt {
	bound := make([]ast.Stmt, 0, len(statements)+1)
	for _, statement := range statements {
		returned, ok := statement.(*ast.ReturnStmt)
		if !ok || returned.Value == nil || deliversReply(returned.Value) {
			bound = append(bound, statement)
			continue
		}
		position := returned.Value.Pos()
		answer := &ast.Ident{Position: position, Name: clauseAnswerName}
		bound = append(bound,
			&ast.VarDeclStmt{Position: position, Name: clauseAnswerName, Type: copyTypeSyntax(declared), Value: returned.Value},
			&ast.ReturnStmt{Position: returned.Position, Value: &ast.MoveExpr{Position: position, Operand: answer}})
	}
	return bound
}

// deliversReply reports a tail resume that deliverReplyOnly has rewritten.
func deliversReply(value ast.Expr) bool {
	call, ok := value.(*ast.CallExpr)
	if !ok {
		return false
	}
	callee, ok := call.Func.(*ast.Ident)
	return ok && (callee.Name == "Effects.tail_resume" || callee.Name == "Effects.tail_proceed")
}

func continuingCallee(node any) *ast.Ident {
	call, ok := node.(*ast.CallExpr)
	if !ok || call == nil {
		return nil
	}
	callee, ok := call.Func.(*ast.Ident)
	if ok && (callee.Name == "Effects.resume" || callee.Name == "Effects.proceed") {
		return callee
	}
	return nil
}

// clauseContinuesElsewhere reports a clause that may have the rest of the computation
// continued outside the driver's loop: from inside itself, or later by whoever it gave the
// continuation to.
func clauseContinuesElsewhere(fn *ast.FuncDecl) bool {
	if _, resumable := clauseContinuation(fn); !resumable {
		return false
	}
	if !slices.Contains(EffectRole(fn), clauseResumesFromDriver) {
		return true
	}
	rest, uses, ended := fn.Params[len(fn.Params)-1].Name, 0, 0
	walkSyntax(reflect.ValueOf(fn.Body), func(node any) {
		switch n := node.(type) {
		case *ast.Ident:
			if n.Name == rest {
				uses++
			}
		case *ast.CallExpr:
			callee, named := n.Func.(*ast.Ident)
			if named && len(n.Args) != 0 && slices.Contains(endingCallees, callee.Name) && movesNamed(n.Args[0], rest) {
				ended++
			}
		}
	})
	return uses != ended
}

// endingCallees use up a continuation without running it.
var endingCallees = []string{"Effects.tail_resume", "Effects.tail_proceed", "Effects.cancel"}

func movesNamed(argument ast.Expr, name string) bool {
	moved, ok := explicitMoveOperand(argument)
	if !ok {
		return false
	}
	ident, ok := moved.(*ast.Ident)
	return ok && ident.Name == name
}

// typeBorrows reports a reference, a view or a string view.
func typeBorrows(typ ast.TypeExpr) bool {
	switch n := typ.(type) {
	case *ast.RefType:
		return true
	case *ast.MutableType:
		return typeBorrows(n.Elem)
	case *ast.OptionalTypeExpr:
		return typeBorrows(n.Value)
	case *ast.NamedType:
		return n.Name == "sview"
	case *ast.BuiltinTypeExpr:
		return n.Name == "view" || n.Name == "sview"
	default:
		return false
	}
}

// layerKey identifies an installation among those a helper can be specialized for.
func (c *effectRewriteContext) layerKey() string {
	key := c.handler.Name
	for _, arg := range c.effect.args {
		key += "\x02" + unparse.FormatType(arg)
	}
	if c.installation != nil {
		key += fmt.Sprintf("\x03%d", c.installation.number)
	}
	return key
}

// performs reports whether an operation written as a call on CALLED belongs to the
// context's effect. Type arguments may be left out of the call.
func (c *effectRewriteContext) performs(called abstractEffect) bool {
	return c.effect.name == called.name && (len(called.args) == 0 || matchTypeArgs(called.args, c.effect.args, nil, nil))
}

// suspends reports whether code in this context can be suspended.
func (c *effectRewriteContext) suspends() bool {
	for ; c != nil; c = c.parent {
		if c.installation != nil {
			return true
		}
	}
	return false
}

// clauseCallee names the clause of an operation, for a generic handler with the type
// arguments of the installed effect.
func (c *effectRewriteContext) clauseCallee(operation string, pos lexer.Pos) ast.Expr {
	bound, _ := c.handler.typeBindings(c.effect)
	return c.handler.clauseCallee(operation, bound, pos)
}

func (h *EffectHandler) clauseCallee(operation string, bound map[string]ast.TypeExpr, pos lexer.Pos) ast.Expr {
	callee := &ast.Ident{Position: pos, Name: h.MethodSymbols[operation]}
	if len(h.Decl.GenericParams) == 0 {
		return callee
	}
	specialized := &ast.SpecializeExpr{Position: pos, Operand: callee}
	for _, param := range h.Decl.GenericParams {
		specialized.TypeArgs = append(specialized.TypeArgs, copyTypeSyntax(bound[param.Name]))
	}
	return specialized
}

func (a *Analyzer) installedEffect(permissions []ast.PermissionRef, handler *EffectHandler) abstractEffect {
	for _, ref := range permissions {
		if effect, ok := a.abstractEffectRef(ref, nil); ok {
			if _, handled := handler.typeBindings(effect); handled {
				return effect
			}
		}
	}
	return abstractEffect{name: handler.EffectName}
}

// handlerCaptureParams are the handler's captures as parameters of a function in any
// module, for the given instance of its effect.
func (a *Analyzer) handlerCaptureParams(handler *EffectHandler, effect abstractEffect) []ast.ParamDecl {
	bound, _ := handler.typeBindings(effect)
	var params []ast.ParamDecl
	a.withResolutionContext(handler.Namespace, handler.Usings, func() {
		for _, param := range handler.Decl.HandlerParams {
			param.Type = substitutedTypeExpr(a.qualifiedTypeExpr(param.Type, handler.typeVariables()), bound)
			params = append(params, param)
		}
	})
	return params
}

// resumableCaptureParams are the parameters that the arguments of an installation of a
// resumable handler are for. It is nil for other handlers.
func (a *Analyzer) resumableCaptureParams(node *ast.CanStmt) []ast.ParamDecl {
	handler, _, ok := a.lookupVisibleEffectHandler(node.HandlerName)
	if !ok || !handler.Resumable {
		return nil
	}
	return a.handlerCaptureParams(handler, a.installedEffect(node.Permissions, handler))
}

// installedCall finds the helper call of `return helper(arguments)`, which may be
// `return try helper(arguments)` and may carry a permission grant.
func installedCall(body []ast.Stmt) *ast.CallExpr {
	if len(body) != 1 {
		return nil
	}
	statement, ok := body[0].(*ast.ReturnStmt)
	if !ok {
		return nil
	}
	value := statement.Value
	for {
		switch n := value.(type) {
		case *ast.CallExpr:
			return n
		case *ast.CanExpr:
			value = n.Expr
		case *ast.TryExpr:
			if n.Fallback != nil || n.Recovery != nil {
				return nil
			}
			value = n.Value
		default:
			return nil
		}
	}
}

// rewriteResumableInstallation lowers the body of `can E with H(...)` for a resumable
// handler. node.HandlerArgs already name the evaluated captures.
func (a *Analyzer) rewriteResumableInstallation(plan *effectHelperPlan, node *ast.CanStmt, context effectRewriteContext) {
	handler := context.handler
	enclosed := context.parent != nil && context.parent.handler != nil && !context.parent.inherited
	call := installedCall(node.Body)
	if plan == nil {
		a.refuseInstallationShape(node, handler)
		return
	}
	plan.installations++
	bindings, _ := handler.typeBindings(context.effect)
	installation := &resumableInstallation{handler: handler, number: plan.installations, module: plan.scope, bindings: bindings, position: node.Pos()}
	context.installation = installation
	captures := context.args
	context.args = nil
	context.parent = directLayers(context.parent)
	var helper *ast.FuncDecl
	failures := len(a.diagnostics)
	if call != nil && !enclosed {
		installation.position = call.Pos()
		a.rewriteEffectTree(plan, reflect.ValueOf(call.Args), effectRewriteContext{parent: context.parent})
		helper = plan.bind(a, call, context)
	} else {
		// Resolve the body anyway, so that the shape is the only thing reported.
		a.rewriteEffectTree(plan, reflect.ValueOf(node.Body), context)
	}
	generator := resumableGenerator{analyzer: a, plan: plan, installation: installation}
	if helper == nil {
		generator.operations()
		if len(a.diagnostics) == failures {
			a.refuseInstallationShape(node, handler)
		}
		return
	}
	generator.install(helper, context.effect)
	call.Func = &ast.Ident{Position: call.Pos(), Name: installation.name("start")}
	prependCallArgs(call, captures)
}

func (a *Analyzer) refuseInstallationShape(node *ast.CanStmt, handler *EffectHandler) {
	a.errorf(node.Pos(), "resumable handler %q must be installed around a single `return helper(arguments)` statement, outside any other handler installation", handler.Decl.HandlerName)
}

// directLayers drops the suspended layers: a computation that a resumable handler drives
// cannot suspend an enclosing one.
func directLayers(context *effectRewriteContext) *effectRewriteContext {
	if context == nil {
		return nil
	}
	parent := directLayers(context.parent)
	if context.installation != nil {
		return parent
	}
	layer := *context
	layer.parent = parent
	return &layer
}

// refuseDeferredSuspension keeps operations of a resumable handler out of deferred code. A
// cancelled computation runs its deferred code on the way out, when nobody can answer.
func (p *effectHelperPlan) refuseDeferredSuspension(a *Analyzer, helper *ast.FuncDecl) {
	walkSyntax(reflect.ValueOf(helper.Body), func(node any) {
		deferred, ok := node.(*ast.DeferStmt)
		if !ok {
			return
		}
		walkSyntax(reflect.ValueOf(deferred.Body), func(node any) {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return
			}
			callee, ok := call.Func.(*ast.Ident)
			if !ok {
				return
			}
			name := callee.Name[strings.LastIndex(callee.Name, ".")+1:]
			role := EffectRole(p.bodies[name])
			if strings.HasPrefix(name, suspensionPrefix) || len(role) != 0 && role[0] == effectRoleSuspended {
				a.errorf(call.Pos(), "deferred code cannot perform an operation of a resumable handler, because a cancelled computation runs it too")
			}
		})
	})
}
