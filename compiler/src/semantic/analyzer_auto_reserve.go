package semantic

import (
	"os"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/reservebounds"
)

// autoReserveDisabledSem opts out of analysis-time auto-reservation.
var autoReserveDisabledSem = os.Getenv("ELISA_NO_AUTO_RESERVE") != ""

// maybeAutoReserveIterFill infers a presize for a `for x in src:` loop that fills a darray, by
// synthesizing `ys.reserve(src.<count>)` and emitting it before the loop (region inference, Phase A).
// The count field is `count` for a darray source and `len` for a borrowed view source. Fixed-size
// list pushes scale the bound (`ys.push([a, b])` reserves `src.<count> * 2`). The darray then never
// reallocates during the fill, and becomes a fixed-footprint citizen that packs densely.
//
// Pure optimization, so the eligibility bar is conservative for safety:
//   - source is a bare identifier of darray or view type — its element count (`.count`/`.len`) is
//     O(1) and re-reading it cannot double-evaluate a side effect (the loop reads the same identifier).
//   - the body grows exactly ONE distinct darray ys via push/extend (in scope, not the source);
//     ambiguous or zero targets are skipped. Over-reserving (e.g. under a `where` filter) is safe.
func (a *Analyzer) maybeAutoReserveIterFill(stmt *ast.IterForStmt, sourceType Type) {
	if autoReserveDisabledSem || stmt == nil || ast.HasSynthesizedPreReserveStmts(stmt) {
		return
	}
	if semanticCloneReserveBoundExpr(stmt.Source) == nil {
		return
	}
	// The source must expose an O(1) element count readable as a plain field: `darray.count` or
	// `view.len`. Both are stable to re-read (the loop reads the same source identifier), so the
	// synthesized `reserve(src.<field>)` cannot double-evaluate a side effect.
	countField := iterSourceCountFieldName(sourceType)
	if countField == "" {
		return
	}
	sourceName := ""
	if srcIdent, ok := stmt.Source.(*ast.Ident); ok {
		sourceName = srcIdent.Name
	}
	preReserves := []ast.Stmt{}
	provenGrowth, growthOrder := collectGrowthTargetCounts(stmt.Body)
	for _, name := range growthOrder {
		growth := provenGrowth[name]
		if sourceName != "" && name == sourceName {
			continue
		}
		sym, ok := a.currentScope.Lookup(name)
		if !ok {
			continue
		}
		if !isDArrayTypeMaybeRef(sym.Type) {
			continue
		}
		analysisOnly := !a.privateFreshDArrayLocals()[name]
		bound := semanticIterSourceCountBound(stmt, countField)
		if bound == nil {
			continue
		}
		if !semanticReserveExprIsIntOne(growth) {
			bound = semanticMultiplyReserveExpr(bound, growth, stmt.Position)
		}
		if !a.reserveBoundResolvableHere(bound) {
			continue
		}
		preReserves = append(preReserves, a.semanticMakeReserveStmt(stmt.Position, name, bound, analysisOnly))
	}
	if len(preReserves) == 0 {
		a.lintUninferredAutoReserveIterFill(stmt, sourceName)
		return
	}
	a.analyzeSynthesizedPreReserves(preReserves, stmt.Body)
	if len(preReserves) == 1 {
		stmt.PreReserve = preReserves[0]
		return
	}
	stmt.PreReserves = preReserves
}

func semanticIterSourceCountBound(stmt *ast.IterForStmt, countField string) ast.Expr {
	if stmt == nil || countField == "" {
		return nil
	}
	sourceClone := semanticCloneReserveBoundExpr(stmt.Source)
	if sourceClone == nil {
		return nil
	}
	return &ast.FieldExpr{Position: stmt.Position, Object: sourceClone, Field: countField}
}

// iterSourceCountFieldName returns the O(1) element-count field for a `for x in src:` source whose
// length is a plain, re-readable field — `count` for a darray, `len` for a borrowed view — or "" for
// any other source (dict/set/range/lazy), which keeps the conservative no-auto-reserve behavior.
func iterSourceCountFieldName(t Type) string {
	if r, ok := t.(*RefType); ok {
		t = r.Elem
	}
	switch StripAggregateStateType(t).(type) {
	case *DArrayType:
		return "count"
	case *ViewType:
		return "len"
	default:
		return ""
	}
}

func (a *Analyzer) maybeAutoReserveCountingFill(stmt *ast.ForStmt) {
	if autoReserveDisabledSem || stmt == nil || ast.HasSynthesizedPreReserveStmts(stmt) {
		return
	}
	loopBound, ok := semanticCountingLoopBoundExpr(stmt)
	if !ok {
		return
	}
	preReserves := []ast.Stmt{}
	provenGrowth, growthOrder := collectGrowthTargetCounts(stmt.Body)
	for _, name := range growthOrder {
		growth := provenGrowth[name]
		sym, ok := a.currentScope.Lookup(name)
		if !ok || !isDArrayTypeMaybeRef(sym.Type) {
			continue
		}
		analysisOnly := !a.privateFreshDArrayLocals()[name]
		bound := semanticCloneReserveBoundExpr(loopBound)
		if bound == nil {
			continue
		}
		if !semanticReserveExprIsIntOne(growth) {
			bound = semanticMultiplyReserveExpr(bound, growth, stmt.Pos())
		}
		if !a.reserveBoundResolvableHere(bound) {
			continue
		}
		preReserves = append(preReserves, a.semanticMakeReserveStmt(stmt.Position, name, bound, analysisOnly))
	}
	if len(preReserves) == 0 {
		return
	}
	a.analyzeSynthesizedPreReserves(preReserves, stmt.Body)
	if len(preReserves) == 1 {
		stmt.PreReserve = preReserves[0]
		return
	}
	stmt.PreReserves = preReserves
}

// reserveBoundResolvableHere reports whether every identifier in a synthesized reserve
// bound resolves in the CURRENT scope — the point just before the loop where the
// `ys.reserve(bound)` statement is emitted. A bound lifted out of a NESTED counting loop
// (collectGrowthTargetCounts multiplies the inner loop's `0..<n` bound into the growth)
// may reference outer-loop BODY locals — `n` in
//
//	for i in 0..<xs.count:
//	    n: usize = i + 1
//	    for j in 0..<n:        # inner bound `n` does not exist before the outer loop
//	        out.push(...)
//
// Hoisting such a bound produced `out.reserve(xs.count * n)` before the outer loop and
// errored "undefined identifier n" (surfacing as an unknown-identifier LLVM-lowering
// crash under -permissive). An unresolvable bound skips the reserve — the target falls
// back to the ordinary grow-on-push path and, for iter fills, the perf lint.
func (a *Analyzer) reserveBoundResolvableHere(bound ast.Expr) bool {
	return reservebounds.IdentifiersResolvable(bound, func(name string) bool { _, ok := a.currentScope.Lookup(name); return ok })
}

// analyzeSynthesizedPreReserves analyzes the reserves inserted ahead of a loop, once the loop body
// shows the growth they serve. A reserve moves the storage, so views into it are stale afterwards,
// but the user never wrote the reserve: the staleness is described after the growth call in BODY
// it was inserted for, such as `darray push of storage`. A view the reserve reads as its receiver
// is not a use the user wrote either, so those uses report nothing.
func (a *Analyzer) analyzeSynthesizedPreReserves(preReserves []ast.Stmt, body []ast.Stmt) {
	savedPendingCount := len(a.pendingStorageViewErrors)
	savedOperation := a.preReserveGrowthOperation
	for _, preReserve := range preReserves {
		a.preReserveGrowthOperation = reservebounds.GrowthOperation(body, synthesizedReserveTarget(preReserve))
		a.analyzeStmt(preReserve)
	}
	a.preReserveGrowthOperation = savedOperation
	a.pendingStorageViewErrors = a.pendingStorageViewErrors[:savedPendingCount]
}

// synthesizedReserveTarget returns the darray a reserve built by semanticMakeReserveStmt grows.
func synthesizedReserveTarget(stmt ast.Stmt) string {
	if exprStmt, ok := stmt.(*ast.ExprStmt); ok {
		if call, ok := exprStmt.Expr.(*ast.CallExpr); ok {
			if field, ok := call.Func.(*ast.FieldExpr); ok {
				if receiver, ok := field.Object.(*ast.Ident); ok {
					return receiver.Name
				}
			}
		}
	}
	return ""
}

func (a *Analyzer) semanticMakeReserveStmt(pos lexer.Pos, target string, bound ast.Expr, analysisOnly bool) ast.Stmt {
	receiver := &ast.Ident{Position: pos, Name: target}
	// A pre-reserve can be retained from a diagnostics-suppressed analysis pass.
	// Save its lexical receiver now: later effect validation may run outside
	// this scope and must not reinterpret a local as a same-named global.
	if a.currentScope != nil {
		if sym, found := a.currentScope.Lookup(target); found {
			if !isGlobalStorageSymbol(sym) {
				sym = nil
			}
			if a.resolvedGlobalStorage == nil {
				a.resolvedGlobalStorage = make(map[*ast.Ident]*Symbol)
			}
			a.resolvedGlobalStorage[receiver] = sym
		}
	}
	call := &ast.CallExpr{
		Position: pos,
		Func:     &ast.FieldExpr{Position: pos, Object: receiver, Field: "reserve"},
		Args:     []ast.Expr{bound},
	}
	a.recordCompilerBuiltinHelperCall(call, "darray.reserve")
	return &ast.ExprStmt{Position: pos, Expr: call, AnalysisOnly: analysisOnly}
}

func (a *Analyzer) lintUninferredAutoReserveIterFill(stmt *ast.IterForStmt, srcName string) {
	target := ""
	for name := range collectGrowthTargetNames(stmt.Body) {
		if name == srcName {
			continue
		}
		sym, ok := a.currentScope.Lookup(name)
		if !ok || !isDArrayTypeMaybeRef(sym.Type) {
			continue
		}
		if target != "" {
			return
		}
		target = name
	}
	if target == "" {
		return
	}
	// Deferred: the remedy this message advertises is "add an explicit `X.reserve(total)`
	// before the loop", so it must not fire when the programmer already wrote one. That check
	// needs the enclosing statement LIST, which is only walkable once the function body is
	// complete, so the decision happens in flushPendingIterFillLint/flushRemainingIterFillLints.
	if a.iterFillLintDecided[stmt] {
		return
	}
	if a.pendingIterFillLints == nil {
		a.pendingIterFillLints = make(map[*ast.IterForStmt]string)
	}
	a.pendingIterFillLints[stmt] = target
}

// isDArrayTypeMaybeRef reports whether t is a darray, looking through a single reference wrapper
// (so a `darray&` parameter and a `darray` local both qualify) and any aggregate-state wrapper.
func isDArrayTypeMaybeRef(t Type) bool {
	if r, ok := t.(*RefType); ok {
		t = r.Elem
	}
	_, ok := StripAggregateStateType(t).(*DArrayType)
	return ok
}

// collectGrowthTargetCounts returns syntactically known per-iteration growth for each receiver
// named by `name.push(...)` or `name.extend(...)` calls in body, and those receivers' names in the
// order the body first grows them.
//
// A caller that emits something per receiver must walk the ORDERED names, not range over the map.
// Go randomizes map iteration, and ranging over it emitted a loop's synthesized `reserve`
// statements in a different order from one compile to the next: the same source built different
// IR, so no two builds of a program were byte-comparable.
func collectGrowthTargetCounts(body []ast.Stmt) (map[string]ast.Expr, []string) {
	return reservebounds.CollectGrowthTargetCounts(body)
}
func collectGrowthTargetNames(body []ast.Stmt) map[string]bool {
	return reservebounds.CollectGrowthTargetNames(body)
}
