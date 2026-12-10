package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A local passed into a threaded call is moved into it (value_threading_functions.go); it
// holds a value again only when the statement writes the call's result back to it.
//
//	prefix <- with_mark(prefix, 1.u8())        # fine: refilled by the same statement
//	other <- with_mark(prefix, 1.u8())         # `prefix` is moved here
//	prefix.count                               # rejected: used after the move
//
// Statements run in order. A branch body is walked on a copy of the state, and afterwards a
// local counts as moved when a path that falls through moved it; a branch that ends in a
// jump drops what it moved. A loop body is walked twice so a move in one iteration meets a
// use in the next. `name <- value` and `name = value` refill the local. Each local is
// reported once, at its first later use. Only declared locals and parameters are tracked,
// never borrows.

// valueThreadMove is where one local was moved, or the zero value while it holds a value.
type valueThreadMove struct {
	at       lexer.Pos
	function string
	place    ast.Expr
	call     ast.Expr
}

type valueThreadSlots []valueThreadMove

// valueThreadRefill is the target a statement writes the call's result back to: one place
// for `place <- call`, or the names of `first, second <- call`.
type valueThreadRefill struct {
	target ast.Expr
	tuple  []ast.TupleBindName
}

type valueThreadMoveChecker struct {
	analyzer  *Analyzer
	functions map[string][]valueThreadFunction
	locals    []string
	slotOf    map[string]int
	borrowed  map[string]bool
	reported  []bool
}

// checkValueThreadingMoves rejects every use of a local after it was moved into a threaded call.
func (a *Analyzer) checkValueThreadingMoves(decls []scopedDecl) {
	functions := map[string][]valueThreadFunction{}
	for _, function := range valueThreadFunctions(decls) {
		functions[function.name] = append(functions[function.name], function)
	}
	if len(functions) == 0 {
		return
	}
	for _, entry := range decls {
		fn, ok := entry.Decl.(*ast.FuncDecl)
		if !ok || len(fn.Body) == 0 {
			continue
		}
		checker := &valueThreadMoveChecker{analyzer: a, functions: functions, slotOf: map[string]int{}, borrowed: map[string]bool{}}
		for _, param := range fn.Params {
			checker.addLocal(param.Name, valueThreadTypeBorrows(param.Type))
		}
		checker.collectLocals(fn.Body)
		checker.reported = make([]bool, len(checker.locals))
		slots := make(valueThreadSlots, len(checker.locals))
		checker.walk(fn.Body, slots)
	}
}

func (c *valueThreadMoveChecker) addLocal(name string, borrows bool) {
	c.locals = append(c.locals, name)
	if _, seen := c.slotOf[name]; !seen {
		c.slotOf[name] = len(c.locals) - 1
	}
	if borrows {
		c.borrowed[name] = true
	}
}

// valueThreadTypeBorrows reports a borrow type: `T&`, `mutable T&` or `lmut T`.
func valueThreadTypeBorrows(typ ast.TypeExpr) bool {
	switch t := typ.(type) {
	case *ast.RefType:
		return true
	case *ast.MutableType:
		return t.Linear || valueThreadTypeBorrows(t.Elem)
	}
	return false
}

// collectLocals records the declared locals of stmts: typed declarations and loop variables.
func (c *valueThreadMoveChecker) collectLocals(stmts []ast.Stmt) {
	for _, stmt := range stmts {
		switch s := stmt.(type) {
		case *ast.VarDeclStmt:
			if s.Type != nil {
				_, takesAddress := s.Value.(*ast.AddrOfExpr)
				c.addLocal(s.Name, valueThreadTypeBorrows(s.Type) || takesAddress)
			}
			c.collectValueLocals(s.Value)
		case *ast.AssignStmt:
			c.collectValueLocals(s.Value)
		case *ast.AugAssignStmt:
			c.collectValueLocals(s.Value)
		case *ast.TupleBindStmt:
			c.collectValueLocals(s.Value)
		case *ast.DiscardStmt:
			c.collectValueLocals(s.Value)
		case *ast.ExprStmt:
			c.collectValueLocals(s.Expr)
		case *ast.IfStmt:
			for _, body := range valueThreadIfBodies(s) {
				c.collectLocals(body)
			}
		case *ast.ForStmt:
			c.addLocal(s.Name, false)
			c.collectLocals(s.Body)
		case *ast.IterForStmt:
			if pattern, ok := s.Pattern.(*ast.MoveBindNamePattern); ok {
				c.addLocal(pattern.Name, false)
			}
			c.collectLocals(s.Body)
		case *ast.ParallelForStmt:
			c.addLocal(s.Name, false)
			c.collectLocals(s.Body)
		case *ast.MatchStmt:
			for _, arm := range s.Arms {
				c.collectLocals(arm.Body)
			}
		default:
			if body, ok := valueThreadNestedBody(stmt); ok {
				c.collectLocals(body)
			}
		}
	}
}

func (c *valueThreadMoveChecker) collectValueLocals(value ast.Expr) {
	if block, ok := value.(*ast.ExprBlock); ok {
		c.collectLocals(block.Stmts)
		c.collectValueLocals(block.Value)
	}
}

func (slots valueThreadSlots) clone() valueThreadSlots {
	return append(valueThreadSlots(nil), slots...)
}

// mergeFrom takes every move of other that slots lacks.
func (slots valueThreadSlots) mergeFrom(other valueThreadSlots) {
	for index := range slots {
		if slots[index].at.Line == 0 && other[index].at.Line != 0 {
			slots[index] = other[index]
		}
	}
}

func (slots valueThreadSlots) clear() {
	for index := range slots {
		slots[index] = valueThreadMove{}
	}
}

// valueThreadEndsInJump reports a statement list whose moves never fall through.
func valueThreadEndsInJump(stmts []ast.Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	switch stmts[len(stmts)-1].(type) {
	case *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt:
		return true
	}
	return false
}

// walk follows stmts in order, updating slots in place.
func (c *valueThreadMoveChecker) walk(stmts []ast.Stmt, slots valueThreadSlots) {
	for _, stmt := range stmts {
		c.reportUses(valueThreadStatementReads(stmt), slots)
		switch s := stmt.(type) {
		case *ast.IfStmt:
			c.walkIf(s.Then, s.Elifs, s.Else, slots)
		case *ast.MatchStmt:
			entry := slots.clone()
			if len(s.Arms) > 0 {
				slots.clear()
			}
			for _, arm := range s.Arms {
				armSlots := entry.clone()
				c.walk(arm.Body, armSlots)
				if !valueThreadEndsInJump(arm.Body) {
					slots.mergeFrom(armSlots)
				}
			}
		case *ast.WhileStmt, *ast.ForStmt, *ast.IterForStmt, *ast.ParallelForStmt:
			body, _ := valueThreadNestedBody(stmt)
			entry := slots.clone()
			c.walk(body, slots)
			c.walk(body, slots)
			slots.mergeFrom(entry)
		default:
			if body, ok := valueThreadScopedBody(stmt); ok {
				c.walk(body, slots)
				continue
			}
			c.walkValue(valueThreadStatementValue(stmt), slots)
			// The statement's value is read before its target is written, so a local moved
			// inside the value and refilled by the statement holds a value again.
			c.statementMoves(stmt, slots)
			if slot, ok := c.slotOf[valueThreadRefilled(stmt)]; ok {
				slots[slot] = valueThreadMove{}
			}
		}
	}
}

// walkIf follows `if: then elif ...: ... else: ...`, each elif being an if nested in the else.
func (c *valueThreadMoveChecker) walkIf(then []ast.Stmt, elifs []ast.ElifClause, otherwise []ast.Stmt, slots valueThreadSlots) {
	elseSlots := slots.clone()
	c.walk(then, slots)
	if valueThreadEndsInJump(then) {
		slots.clear()
	}
	elseJumps := false
	if len(elifs) > 0 {
		c.reportUses([]ast.Expr{elifs[0].Cond}, elseSlots)
		c.walkIf(elifs[0].Body, elifs[1:], otherwise, elseSlots)
	} else {
		c.walk(otherwise, elseSlots)
		elseJumps = valueThreadEndsInJump(otherwise)
	}
	if !elseJumps {
		slots.mergeFrom(elseSlots)
	}
}

func (c *valueThreadMoveChecker) walkValue(value ast.Expr, slots valueThreadSlots) {
	if block, ok := value.(*ast.ExprBlock); ok {
		c.walk(block.Stmts, slots)
		c.walkValue(block.Value, slots)
	}
}

// valueThreadStatementValue is the value a statement computes, which may be a value block.
func valueThreadStatementValue(stmt ast.Stmt) ast.Expr {
	switch s := stmt.(type) {
	case *ast.ExprStmt:
		return s.Expr
	case *ast.VarDeclStmt:
		return s.Value
	case *ast.AssignStmt:
		return s.Value
	case *ast.AugAssignStmt:
		return s.Value
	case *ast.TupleBindStmt:
		return s.Value
	case *ast.DiscardStmt:
		return s.Value
	}
	return nil
}

// valueThreadRefilled is the local a statement writes whole (`name <- v`, `name = v`), or "".
func valueThreadRefilled(stmt ast.Stmt) string {
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		if target, ok := s.Target.(*ast.Ident); ok {
			return target.Name
		}
	case *ast.VarDeclStmt:
		return s.Name
	}
	return ""
}

// reportUses reports every moved local that one of reads reads.
func (c *valueThreadMoveChecker) reportUses(reads []ast.Expr, slots valueThreadSlots) {
	if len(reads) == 0 {
		return
	}
	for slot, move := range slots {
		if move.at.Line == 0 || c.reported[slot] {
			continue
		}
		for _, read := range reads {
			useAt, found := valueThreadFirstUse(read, c.locals[slot])
			if !found {
				continue
			}
			c.reported[slot] = true
			name := c.locals[slot]
			c.analyzer.errorf(useAt, "\"%s\" was moved into \"%s\" at %s (which takes it by value and hands back the updated value) and cannot be used afterwards; use the call's result, or keep \"%s\" by writing %s", name, move.function, move.at.String(), name, valueThreadRender(move.place)+" <- "+valueThreadRender(move.call))
			break
		}
	}
}

// statementMoves records the locals a statement's value moves into threaded calls.
func (c *valueThreadMoveChecker) statementMoves(stmt ast.Stmt, slots valueThreadSlots) {
	switch s := stmt.(type) {
	case *ast.VarDeclStmt:
		c.expressionMoves(s.Value, valueThreadRefill{}, slots)
	case *ast.DiscardStmt:
		c.expressionMoves(s.Value, valueThreadRefill{}, slots)
	case *ast.AssignStmt:
		c.expressionMoves(s.Value, valueThreadRefill{target: s.Target}, slots)
	case *ast.AugAssignStmt:
		c.expressionMoves(s.Value, valueThreadRefill{}, slots)
	case *ast.TupleBindStmt:
		refill := valueThreadRefill{}
		if !s.Declare {
			refill.tuple = s.Names
		}
		c.expressionMoves(s.Value, refill, slots)
	case *ast.ExprStmt:
		// A bare call drops its result; only the calls inside its arguments move anything.
		if call, ok := s.Expr.(*ast.CallExpr); ok {
			for _, arg := range call.Args {
				c.expressionMoves(arg, valueThreadRefill{}, slots)
			}
			return
		}
		c.expressionMoves(s.Expr, valueThreadRefill{}, slots)
	}
}

// expressionMoves records the bare locals expr moves into a threaded call without putting
// them back into refill.
func (c *valueThreadMoveChecker) expressionMoves(expr ast.Expr, refill valueThreadRefill, slots valueThreadSlots) {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return
	}
	if function, place, found := c.threadedCall(call); found {
		if moved, isName := place.(*ast.Ident); isName {
			kept := false
			if function.tupleSlot < 0 {
				kept = valueThreadIsName(refill.target, moved.Name)
			} else if len(refill.tuple) == 2 {
				kept = refill.tuple[function.tupleSlot].Name == moved.Name
			}
			// `xs, last <- pop_last(xs)` reaches here as `last <- pop_last(xs)` claiming `xs`.
			for _, claim := range call.LmutRebindClaims {
				kept = kept || claim.Name == moved.Name
			}
			if slot, tracked := c.slotOf[moved.Name]; tracked && !kept && !c.borrowed[moved.Name] {
				slots[slot] = valueThreadMove{at: moved.Position, function: function.name, place: place, call: call}
			}
		}
	}
	for _, arg := range call.Args {
		c.expressionMoves(arg, valueThreadRefill{}, slots)
	}
}

// threadedCall is the threaded function call reaches and the argument in its threaded slot.
// Calls with named arguments are not matched.
func (c *valueThreadMoveChecker) threadedCall(call *ast.CallExpr) (valueThreadFunction, ast.Expr, bool) {
	for _, argName := range call.ArgNames {
		if argName != "" {
			return valueThreadFunction{}, nil, false
		}
	}
	name, arity := "", len(call.Args)
	var receiver ast.Expr
	switch callee := call.Func.(type) {
	case *ast.Ident:
		name = valueThreadBareName(callee.Name)
	case *ast.FieldExpr:
		name, receiver, arity = callee.Field, callee.Object, arity+1
	default:
		return valueThreadFunction{}, nil, false
	}
	for _, function := range c.functions[name] {
		if function.arity != arity {
			continue
		}
		if receiver == nil {
			return function, call.Args[function.slot], true
		}
		if function.slot == 0 {
			return function, receiver, true
		}
		return function, call.Args[function.slot-1], true
	}
	return valueThreadFunction{}, nil, false
}
