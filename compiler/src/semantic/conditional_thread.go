package semantic

import "elisacore/src/ast"

// A conditional reassignment can thread a binding through a free function
// in every arm. Unlike receiver syntax, only resolved parameter types tell
// us which argument the call actually updates.
type conditionalThread struct {
	target *Symbol
	leaves map[*ast.CallExpr]bool
}

func (a *Analyzer) conditionalAssignment(n *ast.AssignStmt) *conditionalThread {
	id, ok := n.Target.(*ast.Ident)
	if !ok || n.Optional || id.Name == "_" {
		return nil
	}
	value := n.Value
	for {
		block, ok := value.(*ast.ExprBlock)
		if !ok {
			break
		}
		value = block.Value
	}
	if _, ok := value.(*ast.TernaryExpr); !ok {
		return nil
	}
	target, found := a.currentScope.Lookup(id.Name)
	if !found || target == nil || !a.isMutableBinding(id.Name) {
		return nil
	}
	thread := &conditionalThread{target: target, leaves: make(map[*ast.CallExpr]bool)}
	if !thread.collect(value) {
		return nil
	}
	return thread
}

func (thread *conditionalThread) collect(value ast.Expr) bool {
	switch v := value.(type) {
	case *ast.TernaryExpr:
		return thread.collect(v.Value) && thread.collect(v.Alt)
	case *ast.ExprBlock:
		return thread.collect(v.Value)
	case *ast.CanExpr:
		return thread.collect(v.Expr)
	case *ast.CallExpr:
		thread.leaves[v] = false
		return true
	}
	return false
}

// Only the tail call's mutable argument for this exact binding is licensed.
// Conditions, earlier statements, nested calls and other arguments still
// undergo the usual value-block mutation checks.
func (a *Analyzer) threadsConditionalArgument(call *ast.CallExpr, arg ast.Expr, result Type) bool {
	thread := a.conditionalThread
	if thread == nil || !isVoidType(result) {
		return false
	}
	if _, tail := thread.leaves[call]; !tail {
		return false
	}
	name, ok := rootIdentName(arg)
	if !ok {
		return false
	}
	if symbol, found := a.currentScope.Lookup(name); !found || symbol != thread.target {
		return false
	}
	thread.leaves[call] = true
	return true
}

func (thread *conditionalThread) complete() bool {
	if thread == nil {
		return false
	}
	for _, updated := range thread.leaves {
		if !updated {
			return false
		}
	}
	return true
}

// storeScanThreadsVoidCalls reports a conditional assignment whose every arm
// ends in a call that returns nothing: `table <- visit(table, names) if leaf
// else walk(table, names)`. Each result is the threaded argument itself, so the
// assignment stores nothing else. What the calls store is scanned at the calls,
// as are the statements before them and the conditions.
func (a *Analyzer) storeScanThreadsVoidCalls(value ast.Expr) bool {
	switch v := storeScanUnwrap(value).(type) {
	case *ast.TernaryExpr:
		return v != nil && a.storeScanThreadsVoidCalls(v.Value) && a.storeScanThreadsVoidCalls(v.Alt)
	case *ast.ExprBlock:
		return v != nil && a.storeScanThreadsVoidCalls(v.Value)
	case *ast.CallExpr:
		if v == nil {
			return false
		}
		callee, ok := a.resolveReadOnlyScanCallee(v)
		return ok && callee != nil && a.declReturnsVoid(callee)
	}
	return false
}
