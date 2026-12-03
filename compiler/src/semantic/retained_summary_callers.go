package semantic

import (
	"reflect"
	"sort"

	"elisacore/src/ast"
)

// Callers of a changed inferred summary, found from the calls analyzed bodies resolved.
//
// callEdgesOf matches a call to every declaration that shares the callee's last name
// segment, because it also has to answer before a body is analyzed. Two modules that each
// declare `expression` then read as callers of one another, and an edit inside one
// module's call cycle re-analyzes the other module's cycle as well. An analyzed call says
// more: its callee expression has a function type, and that type carries the qualified
// name of the function it was resolved to. The caller closure of a summary update keeps,
// of a call's same-named declarations, those declared under that name. It keeps all of
// them when none is: a callback value, a builtin method, a call that did not type-check.

// currentReturnBorrowCallers maps each function to the functions whose bodies may call
// it, by callee name, in source order of the callers.
func (r *RetainedAnalysis) currentReturnBorrowCallers(a *Analyzer) map[*ast.FuncDecl][]*ast.FuncDecl {
	callers := map[*ast.FuncDecl][]*ast.FuncDecl{}
	if r == nil || a == nil {
		return callers
	}
	var functions []*ast.FuncDecl
	seen := map[*ast.FuncDecl]bool{}
	for _, sd := range r.decls {
		for _, fn := range bodyFunctions(sd.Decl) {
			fn = a.readDecl(fn)
			if fn == nil || fn.Body == nil || seen[fn] {
				continue
			}
			seen[fn] = true
			functions = append(functions, fn)
		}
	}
	sort.Slice(functions, func(i, j int) bool {
		left, right := functions[i].Pos(), functions[j].Pos()
		if left.File != right.File {
			return left.File < right.File
		}
		if left.Offset != right.Offset {
			return left.Offset < right.Offset
		}
		return functions[i].Name < functions[j].Name
	})
	for _, caller := range functions {
		for _, callee := range a.callEdgesOf(caller) {
			callee = a.readDecl(callee)
			if callee == nil || callee.Body == nil || a.funcDeclSymbols[callee] == nil {
				continue
			}
			callers[callee] = append(callers[callee], caller)
		}
	}
	return callers
}

// retainedResolvedCallees answers which same-named declarations an analyzed body calls.
// Each caller's body is walked once, when a closure first asks about it.
type retainedResolvedCallees struct {
	analyzer *Analyzer
	retained *RetainedAnalysis
	callees  map[*ast.FuncDecl]map[*ast.FuncDecl]bool
}

// calls reports whether caller's analyzed body may call callee. A summary the caller's
// last late pass consulted counts as a call, whatever its callee expression says.
func (resolved *retainedResolvedCallees) calls(caller, callee *ast.FuncDecl) bool {
	return resolved.of(caller)[callee] || resolved.retained.rbDeps[caller][callee] || resolved.retained.rbStaleDeps[caller][callee]
}

func (resolved *retainedResolvedCallees) of(caller *ast.FuncDecl) map[*ast.FuncDecl]bool {
	if callees, walked := resolved.callees[caller]; walked {
		return callees
	}
	a := resolved.analyzer
	callees := map[*ast.FuncDecl]bool{}
	resolved.callees[caller] = callees
	if caller == nil || caller.Body == nil {
		return callees
	}
	a.callEdgesOf(nil) // builds callDeclsByName
	fillMayAdoptWalk(reflect.ValueOf(caller.Body), func(node any) {
		call, isCall := node.(*ast.CallExpr)
		if !isCall || call == nil {
			return
		}
		target := call.Func
		typeName := resolved.calleeTypeName(target)
		if special, isSpecialized := target.(*ast.SpecializeExpr); isSpecialized && special != nil {
			target = special.Operand
			if typeName == "" {
				typeName = resolved.calleeTypeName(target)
			}
		}
		spelled := ""
		switch callee := target.(type) {
		case *ast.Ident:
			spelled = callee.Name
		case *ast.FieldExpr:
			spelled = callee.Field
		}
		candidates := a.callDeclsByName[fillMayAdoptLastSegment(spelled)]
		declared := 0
		if typeName != "" {
			for _, candidate := range candidates {
				if resolved.declaredName(candidate) == typeName {
					callees[a.readDecl(candidate)] = true
					declared++
				}
			}
		}
		if declared != 0 {
			return
		}
		for _, candidate := range candidates {
			callees[a.readDecl(candidate)] = true
		}
	})
	return callees
}

// calleeTypeName is the qualified function name the callee expression was resolved to,
// or "" when analysis recorded no named function type for it.
func (resolved *retainedResolvedCallees) calleeTypeName(callee ast.Expr) string {
	if callee == nil {
		return ""
	}
	functionType, isFunction := resolved.analyzer.exprType(callee).(*FuncType)
	if !isFunction || functionType == nil {
		return ""
	}
	return functionType.Name
}

// declaredName is the qualified name of decl's own function type.
func (resolved *retainedResolvedCallees) declaredName(decl *ast.FuncDecl) string {
	symbol := resolved.analyzer.funcDeclSymbols[resolved.analyzer.readDecl(decl)]
	if symbol == nil {
		return ""
	}
	functionType, isFunction := symbol.Type.(*FuncType)
	if !isFunction || functionType == nil {
		return ""
	}
	return functionType.Name
}

// resolvedReturnBorrowCallerClosure is roots plus every function whose analyzed body
// transitively calls one of them. r.rbCallers holds the by-name callers on entry; on
// return the callers this closure walked no longer appear under callees they do not
// call, so the components and the late pass read the same narrowed graph.
func (r *RetainedAnalysis) resolvedReturnBorrowCallerClosure(a *Analyzer, roots []*ast.FuncDecl) map[*ast.FuncDecl]bool {
	resolved := &retainedResolvedCallees{analyzer: a, retained: r, callees: map[*ast.FuncDecl]map[*ast.FuncDecl]bool{}}
	affected := map[*ast.FuncDecl]bool{}
	work := make([]*ast.FuncDecl, 0, len(roots))
	for _, fn := range roots {
		if !affected[fn] {
			affected[fn] = true
			work = append(work, fn)
		}
	}
	for len(work) > 0 {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		for _, caller := range r.rbCallers[fn] {
			if !affected[caller] && resolved.calls(caller, fn) {
				affected[caller] = true
				work = append(work, caller)
			}
		}
	}
	notCalling := map[*ast.FuncDecl]map[*ast.FuncDecl]bool{}
	for caller := range resolved.callees {
		for _, callee := range a.callEdgesOf(caller) {
			callee = a.readDecl(callee)
			if resolved.calls(caller, callee) {
				continue
			}
			if notCalling[callee] == nil {
				notCalling[callee] = map[*ast.FuncDecl]bool{}
			}
			notCalling[callee][caller] = true
		}
	}
	for callee, strangers := range notCalling {
		kept := r.rbCallers[callee][:0]
		for _, caller := range r.rbCallers[callee] {
			if !strangers[caller] {
				kept = append(kept, caller)
			}
		}
		r.rbCallers[callee] = kept
	}
	return affected
}
