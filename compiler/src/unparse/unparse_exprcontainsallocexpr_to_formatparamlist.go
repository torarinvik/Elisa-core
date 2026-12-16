package unparse

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"strings"
)

func exprContainsAllocExpr(expr ast.Expr) bool {
	switch n := expr.(type) {
	case nil:
		return false
	case *ast.AllocExpr:
		return exprContainsAllocExpr(n.Owner) || exprContainsAllocExpr(n.Value)
	case *ast.CanExpr:
		return exprContainsAllocExpr(n.Expr)
	case *ast.BinaryExpr:
		return exprContainsAllocExpr(n.Left) || exprContainsAllocExpr(n.Right)
	case *ast.UnaryExpr:
		return exprContainsAllocExpr(n.Operand)
	case *ast.CallExpr:
		if exprContainsAllocExpr(n.Func) {
			return true
		}
		if exprContainsAllocExpr(n.SafeReceiver) {
			return true
		}
		for _, arg := range n.Args {
			if exprContainsAllocExpr(arg) {
				return true
			}
		}
		return false
	case *ast.FieldExpr:
		return exprContainsAllocExpr(n.Object)
	case *ast.IndexExpr:
		return exprContainsAllocExpr(n.Object) || exprContainsAllocExpr(n.Index) || exprContainsAllocExpr(n.Fallback)
	case *ast.SliceExpr:
		return exprContainsAllocExpr(n.Object) || exprContainsAllocExpr(n.Start) || exprContainsAllocExpr(n.End)
	case *ast.CastExpr:
		return exprContainsAllocExpr(n.Operand)
	case *ast.ListLitExpr:
		for _, item := range n.Elems {
			if exprContainsAllocExpr(item) {
				return true
			}
		}
		return exprContainsAllocExpr(n.Owner)
	case *ast.StructLitExpr:
		for _, arg := range n.Args {
			if exprContainsAllocExpr(arg) {
				return true
			}
		}
		return false
	case *ast.RecordUpdateExpr:
		if exprContainsAllocExpr(n.Base) {
			return true
		}
		for _, arg := range n.Args {
			if exprContainsAllocExpr(arg) {
				return true
			}
		}
		return false
	case *ast.TupleExpr:
		for _, elem := range n.Elems {
			if exprContainsAllocExpr(elem) {
				return true
			}
		}
		return false
	case *ast.ListComprehensionExpr:
		return exprContainsAllocExpr(n.Value) || exprContainsAllocExpr(n.Source) || exprContainsAllocExpr(n.RangeEnd) || exprContainsAllocExpr(n.RangeStep) || exprContainsAllocExpr(n.Filter) || exprContainsAllocExpr(n.Owner)
	case *ast.ParenExpr:
		return exprContainsAllocExpr(n.Inner)
	case *ast.TernaryExpr:
		return exprContainsAllocExpr(n.Value) || exprContainsAllocExpr(n.Cond) || exprContainsAllocExpr(n.Alt)
	case *ast.AddrOfExpr:
		return exprContainsAllocExpr(n.Operand)
	case *ast.SpecializeExpr:
		return exprContainsAllocExpr(n.Operand)
	case *ast.TryExpr:
		return exprContainsAllocExpr(n.Value) || exprContainsAllocExpr(n.Fallback)
	case *ast.CatchExpr:
		return exprContainsAllocExpr(n.Value)
	case *ast.UnwrapElseExpr:
		return exprContainsAllocExpr(n.Value) || exprContainsAllocExpr(n.Fallback)
	case *ast.OptionalBindExpr:
		return exprContainsAllocExpr(n.Value)
	default:
		return false
	}
}
func formatSingleStmtCanBlock(stmt *ast.CanStmt) (string, bool) {
	if stmt == nil || stmt.SuppressPermissionInference || len(stmt.Body) != 1 {
		return "", false
	}
	return formatInlineCanStmt(stmt.Body[0], stmt.Permissions)
}
func (f *formatter) writeStmt(level int, stmt ast.Stmt) {
	if stmt == nil {
		return
	}
	switch n := stmt.(type) {
	case *ast.AssignStmt:
		op := " <- "
		if n.Optional {
			op = " ?= "
		}
		f.writePrefixedMultiline(level, "", formatExpr(n.Target)+op+formatExpr(n.Value))
	case *ast.AugAssignStmt:
		f.writePrefixedMultiline(level, "", formatExpr(n.Target)+" "+lexer.TokenName(n.Op)+" "+formatExpr(n.Value))
	case *ast.AsRefAssignStmt:
		line := formatExpr(n.Target) + " as"
		if n.AsKind != "" {
			line += " " + n.AsKind
		}
		line += " <- " + formatExpr(n.Value)
		f.writePrefixedMultiline(level, "", line)
	case *ast.VarDeclStmt:
		if n.Type == nil {
			f.writePrefixedMultiline(level, "", n.Name+" = "+formatExpr(n.Value))
			return
		}
		line := n.Name + ": "
		if n.BindingExplicit {
			if n.Mutable {
				line = "mutable " + line
			} else {
				line = "const " + line
			}
		} else if n.Mutable && n.Owner == nil {
			line += "mutable "
		}
		line += formatTypeExpr(n.Type)
		if n.Owner != nil {
			line += " in " + formatExpr(n.Owner)
			f.writePrefixedMultiline(level, "", line)
			return
		}
		if n.Value != nil {
			line += " = " + formatExpr(n.Value)
		}
		f.writePrefixedMultiline(level, "", line)
	case *ast.LetDestructureStmt:
		f.writePrefixedMultiline(level, "", "let "+formatMoveBindPattern(n.Pattern)+" = "+formatExpr(n.Value))
	case *ast.TupleBindStmt:
		names := make([]string, 0, len(n.Names))
		for _, name := range n.Names {
			names = append(names, name.Name)
		}
		op := " <- "
		if n.Declare {
			op = " = "
		}
		f.writePrefixedMultiline(level, "", strings.Join(names, ", ")+op+formatExpr(n.Value))
	case *ast.MoveBindStmt:
		line := formatExpr(n.Value)
		if _, ok := n.Value.(*ast.MoveExpr); !ok {
			line = "move " + line
		}
		if n.Store != nil {
			line += " in " + formatExpr(n.Store)
		}
		line += " as " + formatMoveBindPattern(n.Pattern)
		f.writePrefixedMultiline(level, "", line)
	case *ast.DeferStmt:
		mode := "block"
		if n.Mode == ast.DeferModeFunction {
			mode = "function"
		}
		f.writeLine(level, "defer "+mode+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ReturnStmt:
		if n.Value == nil {
			f.writeLine(level, "return")
			return
		}
		f.writePrefixedMultiline(level, "return ", formatExpr(n.Value))
	case *ast.BreakStmt:
		f.writeLine(level, "break")
	case *ast.ContinueStmt:
		f.writeLine(level, "continue")
	case *ast.IfStmt:
		if f.writeControlGuard(level, n) {
			return
		}
		f.writeLine(level, formatIfHeader("if", n.Hint, n.Cond))
		for _, stmt := range n.Then {
			f.writeStmt(level+1, stmt)
		}
		for _, elif := range n.Elifs {
			f.writeLine(level, formatIfHeader("elif", elif.Hint, elif.Cond))
			for _, stmt := range elif.Body {
				f.writeStmt(level+1, stmt)
			}
		}
		if len(n.Else) > 0 {
			f.writeLine(level, "else:")
			for _, stmt := range n.Else {
				f.writeStmt(level+1, stmt)
			}
		}
	case *ast.WhileStmt:
		f.writeLine(level, formatIfHeader("while", n.Hint, n.Cond))
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ForStmt:
		line := "for "
		if n.Reverse {
			line += "rev "
		}
		line += n.Name + " in " + formatExpr(n.Start) + " " + lexer.TokenName(n.Op) + " " + formatExpr(n.End)
		if n.Step != nil {
			line += " .. " + formatExpr(n.Step)
		}
		line += ":"
		f.writeLine(level, line)
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.IterForStmt:
		line := "for "
		// IterBindRef is not spelled: the surface `ref` binder was removed, and the
		// mode now only arises from parse recovery or the analyzer's affine
		// auto-borrow — formatting it back out would emit invalid syntax. Only
		// `mutable` has a surface spelling.
		if n.Mode == ast.IterBindMutableRef {
			line += "mutable "
		}
		sourceText := formatExpr(n.Source)
		var wherePredicate ast.Expr
		if source, predicate, ok := iterForWhereSource(n.Source); ok {
			sourceText = formatExpr(source)
			wherePredicate = predicate
		}
		if n.Reverse {
			sourceText = "rev(" + sourceText + ")"
		}
		line += formatMoveBindPattern(n.Pattern) + " in " + sourceText
		if wherePredicate != nil {
			line += " where " + formatExpr(wherePredicate)
		}
		if n.PatternFilter != nil {
			line += " where "
			if n.PatternFilterSubject != "" {
				line += n.PatternFilterSubject + " is "
			}
			line += formatMatchPattern(n.PatternFilter)
			if n.WhereFilter != nil {
				line += ": " + formatExpr(n.WhereFilter)
			}
		} else if n.WhereFilter != nil {
			line += " where " + formatExpr(n.WhereFilter)
		}
		if n.Filter != nil {
			line += " if " + formatExpr(n.Filter)
		}
		line += ":"
		f.writeLine(level, line)
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ParallelForStmt:
		line := "parallel for " + n.Name
		if n.IndexName != "" {
			line += " at " + n.IndexName
		}
		line += " in " + formatExpr(n.Source) + ":"
		f.writeLine(level, line)
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.MatchStmt:
		f.writeLine(level, formatMatchHeader("match", n.Value, n.Store))
		f.writeMatchArms(level, n.Arms)
	case *ast.ExpectPatternStmt:
		patterns := make([]string, 0, len(n.Patterns))
		for _, pattern := range n.Patterns {
			patterns = append(patterns, formatMatchPattern(pattern))
		}
		f.writeLine(level, "expect "+formatExpr(n.Value)+" as "+strings.Join(patterns, " | "))
	case *ast.InStoreStmt:
		f.writeLine(level, "in "+formatExpr(n.Store)+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.CanStmt:
		if n.HandlerName == "" {
			if line, ok := formatSingleStmtCanBlock(n); ok {
				f.writePrefixedMultiline(level, "", line)
				return
			}
		}
		keyword := "can"
		if n.SuppressPermissionInference {
			keyword = "trusted"
		}
		line := keyword + " " + formatPermissionRefSurfaceList(n.Permissions)
		if n.HandlerName != "" {
			args := make([]string, 0, len(n.HandlerArgs))
			for _, arg := range n.HandlerArgs {
				args = append(args, formatExpr(arg))
			}
			line += " with " + ast.ModulePathSpelling(n.HandlerName) + "(" + strings.Join(args, ", ") + ")"
		}
		f.writeLine(level, line+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ScopeStmt:
		f.writeLine(level, "scope "+formatExpr(n.Guard)+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.PoolStmt:
		if n.Nursery {
			header := "nursery"
			if n.BorrowedPool != "" {
				header += " on(" + n.BorrowedPool + ")"
			} else if !n.DefaultWorkers {
				header += " workers(" + formatExpr(n.Workers) + ")"
			}
			f.writeLine(level, header+":")
			body := n.Body
			if len(body) >= 2 {
				if group, ok := body[0].(*ast.VarDeclStmt); ok && group != nil {
					newCall, isNewCall := group.Value.(*ast.CallExpr)
					if wait, ok := body[len(body)-1].(*ast.ExprStmt); ok && wait != nil {
						if call, isWaitCall := wait.Expr.(*ast.CallExpr); isNewCall && isWaitCall && unparseCallName(newCall) == "task_group_new" && unparseCallName(call) == "task_group_wait_all" {
							body = body[1 : len(body)-1]
						}
					}
				}
			}
			for _, stmt := range body {
				f.writeStmt(level+1, stmt)
			}
		} else {
			f.writeLine(level, "pool "+n.Name+"("+formatExpr(n.Workers)+"):")
			for _, stmt := range n.Body {
				f.writeStmt(level+1, stmt)
			}
		}
	case *ast.LockStmt:
		f.writeLine(level, "lock "+formatExpr(n.Mutex)+" as "+n.GuardName+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.PassStmt:
		f.writeLine(level, "pass")
	case *ast.SignalStmt:
		f.writeLine(level, "signal "+formatPermissionRefSurfaceList(n.Permissions))
	case *ast.PanicStmt:
		f.writePrefixedMultiline(level, "", "panic("+formatExpr(n.Message)+")")
	case *ast.ExprStmt:
		f.writePrefixedMultiline(level, "", formatExpr(n.Expr))
	case *ast.StaticIfStmt:
		f.writeLine(level, "static if "+formatExpr(n.Cond)+":")
		for _, stmt := range n.Then {
			f.writeStmt(level+1, stmt)
		}
		for _, elif := range n.Elifs {
			f.writeLine(level, "static elif "+formatExpr(elif.Cond)+":")
			for _, stmt := range elif.Body {
				f.writeStmt(level+1, stmt)
			}
		}
		if len(n.Else) > 0 {
			f.writeLine(level, "static else:")
			for _, stmt := range n.Else {
				f.writeStmt(level+1, stmt)
			}
		}
	case *ast.StaticErrorStmt:
		f.writePrefixedMultiline(level, "", "static error("+formatExpr(n.Message)+")")
	case *ast.StaticAssertStmt:
		if n.Message != nil {
			f.writePrefixedMultiline(level, "", "static assert "+formatExpr(n.Cond)+", "+formatExpr(n.Message))
		} else {
			f.writePrefixedMultiline(level, "", "static assert "+formatExpr(n.Cond))
		}
	case *ast.AssertByStmt:
		opener := " by:"
		if n.Scoped {
			opener = " by scoped:"
			if n.ScopedTheory != "" {
				opener += " " + n.ScopedTheory
			}
		}
		f.writeLine(level, "assert "+formatExpr(n.Cond)+opener)
		for _, stmt := range n.Proof {
			f.writeStmt(level+1, stmt)
		}
	case *ast.ProofBlockStmt:
		f.writeLine(level, "proof "+formatExpr(n.Goal)+":")
		for _, stmt := range n.Proof {
			f.writeStmt(level+1, stmt)
		}
	case *ast.AssertHoleStmt:
		f.writeLine(level, "assert ?")
	case *ast.ProofUseStmt:
		parts := make([]string, 0, len(n.Citations))
		for _, citation := range n.Citations {
			parts = append(parts, formatExpr(citation))
		}
		f.writeLine(level, "use "+strings.Join(parts, ", "))
	case *ast.StaticAssertBlockStmt:
		f.writeLine(level, "static assert:")
		for _, item := range n.Assertions {
			if item.Message != nil {
				f.writePrefixedMultiline(level+1, "", formatExpr(item.Cond)+", "+formatExpr(item.Message))
			} else {
				f.writePrefixedMultiline(level+1, "", formatExpr(item.Cond))
			}
		}
	case *ast.StaticBlockStmt:
		f.writeLine(level, "static:")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.DiscardStmt:
		if block, ok := n.Value.(*ast.ExprBlock); ok && block.Value == nil {
			header := "_ ="
			if len(block.Captures) > 0 {
				header += " |" + strings.Join(block.Captures, ", ") + "|"
			}
			f.writeLine(level, header)
			for _, stmt := range block.Stmts {
				f.writeStmt(level+1, stmt)
			}
			return
		}
		f.writePrefixedMultiline(level, "", "_ = "+formatExpr(n.Value))
	case *ast.RegionStmt:
		if len(n.Body) != 0 || n.OwnerName != "" {
			line := "with arena " + n.Name
			if n.Capacity != nil {
				line += "(" + formatExpr(n.Capacity) + ")"
			}
			line += " as " + n.OwnerName + ":"
			f.writeLine(level, line)
			for _, stmt := range n.Body {
				f.writeStmt(level+1, stmt)
			}
			return
		}
		line := "region " + n.Name
		if n.Capacity != nil {
			line += "(" + formatExpr(n.Capacity) + ")"
		}
		f.writeLine(level, line)
	case *ast.DestroyStmt:
		f.writeLine(level, "destroy "+n.Name)
	case *ast.MarkStmt:
		f.writeLine(level, "mark "+n.RegionName+" as "+n.Name)
	case *ast.CheckpointStmt:
		line := "checkpoint " + n.Name + " = " + formatExpr(n.Target)
		if len(n.Body) != 0 {
			line += ":"
		}
		f.writeLine(level, line)
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.GroupedCheckpointStmt:
		parts := make([]string, 0, len(n.Targets))
		for _, target := range n.Targets {
			parts = append(parts, formatExpr(target))
		}
		f.writeLine(level, "checkpoint "+strings.Join(parts, ", ")+":")
		for _, stmt := range n.Body {
			f.writeStmt(level+1, stmt)
		}
	case *ast.RestoreStmt:
		f.writeLine(level, "restore "+n.RegionName+" from "+n.MarkName)
	case *ast.RestoreCheckpointStmt:
		f.writeLine(level, "restore "+n.Name)
	case *ast.ResetStmt:
		f.writeLine(level, "reset "+n.Name)
	}
}
