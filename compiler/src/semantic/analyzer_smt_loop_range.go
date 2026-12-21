package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"slices"
)

// recordForRangeSMTFact gives the body of `for i in start..<end:` the SMT path fact
// `start <= i and i < end`.
//
// The body is analyzed once and the fact is assumed at the top of EVERY iteration, while `start`
// and `end` are evaluated once at loop entry. The fact is therefore recorded only when both bounds
// are loop-invariant by construction (see forRangeBoundStable): built from constants, literals,
// immutable bindings and `.count`/`.len` of immutable non-`mutable` bindings — the same stability
// stage0 already assumes for a `requires` fact over such a length. The loop variable itself is an
// immutable per-iteration binding. Only the plain ascending form (no step, `..<`) is modeled: the
// body runs only when start < end, and every visited value lies in [start, end).
func (a *Analyzer) recordForRangeSMTFact(stmt *ast.ForStmt, loopScope *Scope, loopType Type) {
	if a == nil || stmt == nil || loopScope == nil || stmt.Reverse || stmt.Step != nil || stmt.Op != lexer.TOKEN_RANGE_LT {
		return
	}
	a.rangeLoopBody = stmt.Body
	a.recordAscendingRangeFacts(loopScope, loopType, stmt.Position, stmt.Name, stmt.Start, stmt.End)
	a.rangeLoopBody = nil
}

// elementWrittenView reports a view held by value whose elements the loop body being
// entered may store to, but which it never rebinds: its length is the same at every
// iteration, as an element store changes no header.
func (a *Analyzer) elementWrittenView(expr ast.Expr) bool {
	id, ok := stripOptimizationParens(expr).(*ast.Ident)
	if !ok || a.rangeLoopBody == nil {
		return false
	}
	sym, found := a.currentScope.Lookup(id.Name)
	if !found || sym == nil || (sym.Kind != SymbolLocal && sym.Kind != SymbolParam) {
		return false
	}
	if _, view := sym.Type.(*ViewType); !view {
		return false
	}
	return !loopWrittenRoots(a.rangeLoopBody)[id.Name] || loopElementOnlyRoots(a.rangeLoopBody)[id.Name]
}

func (a *Analyzer) recordComprehensionRangeFacts(expr *ast.ListComprehensionExpr, scope *Scope, item Type) {
	if !a.smtEnabled || expr.RangeStep != nil || expr.RangeOp != lexer.TOKEN_RANGE_LT || expr.Name == "_" {
		return
	}
	// The emitted loop converts both endpoints to the common type. Do
	// not compare a converted index with an endpoint that may have wrapped.
	for _, bound := range []ast.Expr{expr.Source, expr.RangeEnd} {
		if SameType(a.exprType(bound), item) {
			continue
		}
		if value, ok := a.constIntValue(bound); !ok || !smtTypeFitsValue(item, value) {
			return
		}
	}
	a.recordAscendingRangeFacts(scope, item, expr.Position, expr.Name, expr.Source, expr.RangeEnd)
}

func (a *Analyzer) recordAscendingRangeFacts(loopScope *Scope, loopType Type, pos lexer.Pos, name string, start, end ast.Expr) {
	if _, _, ok := smtIntWidthSign(loopType); !ok {
		return
	}
	if !a.forRangeBoundStable(start, 0) || !a.forRangeBoundStable(end, 0) {
		return
	}
	// Bounds are evaluated before binding the index. A same-named outer
	// value would otherwise turn the upper bound into index < index.
	if slices.Contains(exprIdentNames(start), name) || slices.Contains(exprIdentNames(end), name) {
		return
	}
	lowerIndex := &ast.Ident{Position: pos, Name: name}
	upperIndex := &ast.Ident{Position: pos, Name: name}
	a.exprTypes[lowerIndex] = loopType
	a.exprTypes[upperIndex] = loopType
	lower := &ast.BinaryExpr{Position: pos, Op: lexer.TOKEN_LTEQ, Left: start, Right: lowerIndex}
	upper := &ast.BinaryExpr{Position: pos, Op: lexer.TOKEN_LT, Left: upperIndex, Right: end}
	for _, fact := range []*ast.BinaryExpr{lower, upper} {
		a.exprTypes[fact] = &BuiltinType{Name: "bool"}
		a.recordSMTAssertFactInScope(loopScope, fact)
	}
}

// stableStoragePath reports whether expr names storage whose length cannot change while the
// binding is in scope: an immutable local or parameter that is no `mutable` reference, or a
// field path below one. A shared reference keeps its referent unchanged, because a call
// may not pass overlapping memory to a mutable parameter beside it without Unsafe.Alias.
func (a *Analyzer) stableStoragePath(expr ast.Expr, depth int) bool {
	if expr == nil || depth > 16 || a.currentScope == nil {
		return false
	}
	switch n := stripOptimizationParens(expr).(type) {
	case *ast.Ident:
		sym, found := a.currentScope.Lookup(n.Name)
		if !found || sym == nil || (sym.Kind != SymbolLocal && sym.Kind != SymbolParam) {
			return false
		}
		return !symbolRootMutable(sym)
	case *ast.FieldExpr:
		return a.stableStoragePath(n.Object, depth+1)
	}
	return false
}

// forRangeBoundStable reports whether a range bound denotes the same value at every iteration:
// integer literals and constants, immutable non-`mutable`-ref bindings, `.count`/`.len` of such a
// binding or of a field path below one, value-preserving casts of a stable bound, and sums,
// differences and products of stable bounds. Anything else (calls, mutable roots) is rejected.
func (a *Analyzer) forRangeBoundStable(expr ast.Expr, depth int) bool {
	if expr == nil || depth > 16 || a.currentScope == nil {
		return false
	}
	switch n := expr.(type) {
	case *ast.IntLit:
		return true
	case *ast.ParenExpr:
		return a.forRangeBoundStable(n.Inner, depth+1)
	case *ast.Ident:
		if _, ok := a.constIntValue(n); ok {
			return true
		}
		sym, found := a.currentScope.Lookup(n.Name)
		if !found || sym == nil {
			return false
		}
		if sym.Kind != SymbolLocal && sym.Kind != SymbolParam {
			return false
		}
		return !symbolRootMutable(sym)
	case *ast.FieldExpr:
		if n.Field != "count" && n.Field != "len" {
			return false
		}
		return a.stableStoragePath(n.Object, depth+1) || a.elementWrittenView(n.Object)
	case *ast.CastExpr:
		return a.forRangeBoundStable(n.Operand, depth+1)
	case *ast.BinaryExpr:
		switch n.Op {
		case lexer.TOKEN_PLUS, lexer.TOKEN_MINUS, lexer.TOKEN_STAR:
			return a.forRangeBoundStable(n.Left, depth+1) && a.forRangeBoundStable(n.Right, depth+1)
		case lexer.TOKEN_SLASH, lexer.TOKEN_PERCENT:
			// A quotient or remainder by a constant other than nought cannot trap.
			divisor, constant := a.constIntValue(n.Right)
			return constant && divisor != 0 && a.forRangeBoundStable(n.Left, depth+1)
		}
		return false
	}
	return false
}
