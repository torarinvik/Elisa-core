package semantic

import (
	"fmt"
	"sort"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// bodyReplay analyzes declarations again whose analysis rested on facts that changed.
type bodyReplay struct {
	decls []scopedDecl
	start int // the diagnostics before this one come from the declaration phase and stay
	// owners holds the declarations by position. Neither moves while bodies are analyzed
	// again, so the first one that drops diagnostics builds it for all.
	owners map[string][]ast.Decl
}

// analyzeAgain replaces what the last analysis of scoped reported and recorded.
func (replay *bodyReplay) analyzeAgain(a *Analyzer, scoped scopedDecl) {
	replay.forget(a, scoped)
	scoped.effectsRewritten = true // the first analysis rewrote the handlers in the body itself
	a.analyzeScopedDecl(scoped)
	if a.retained != nil {
		a.retained.bodyEnd = len(a.diagnostics)
	}
}

// forgetDiagnostics drops at once what the analyses of all these declarations reported, so that
// analyzeAgain only has to look through what has been reported since: a callee that is analyzed
// first reports in its caller's turn.
func (replay *bodyReplay) forgetDiagnostics(a *Analyzer, all []scopedDecl) {
	forgotten := map[ast.Decl]bool{}
	var functions []*ast.FuncDecl
	for _, scoped := range all {
		forgotten[scoped.Decl] = true
		for _, fn := range bodyFunctions(scoped.Decl) {
			forgotten[fn] = true
			functions = append(functions, fn)
		}
	}
	replay.dropDiagnostics(a, forgotten, functions)
	replay.start = len(a.diagnostics)
}

// forget drops the diagnostics of a declaration's bodies and the facts that a new analysis
// would not overwrite.
func (replay *bodyReplay) forget(a *Analyzer, scoped scopedDecl) {
	forgotten := map[ast.Decl]bool{scoped.Decl: true}
	functions := bodyFunctions(scoped.Decl)
	for _, fn := range functions {
		forgotten[fn] = true
	}
	replay.dropDiagnostics(a, forgotten, functions)
	for _, fn := range functions {
		delete(a.effectReads, fn)
		a.forgetRequiresReport(fn)
		delete(a.ambientFillAnalyzed, fn)
		delete(a.storeFlowBinderIndexes, fn)
		delete(a.storeScanIndexCache, fn)
		clearRetainedSummaryDependentExprFacts(a, fn)
		a.removeDisjointCallSitesForCaller(fn)
	}
	// The new analysis may no longer defer any checks. Discard the old frame so an absent
	// replacement cannot leave obsolete pending nodes in the late pass.
	frames := a.returnBorrowLateFrames[:0]
	for _, late := range a.returnBorrowLateFrames {
		if late.frame == nil || !forgotten[late.frame.fn] {
			frames = append(frames, late)
		}
	}
	a.returnBorrowLateFrames = frames
}

func (replay *bodyReplay) dropDiagnostics(a *Analyzer, forgotten map[ast.Decl]bool, functions []*ast.FuncDecl) {
	r := a.retained
	end := len(a.diagnostics)
	if r != nil {
		end = min(end, r.bodyEnd)
		for _, fn := range functions {
			delete(r.windows, fn)
		}
	}
	drop := map[int]bool{}
	for i := max(replay.start, 0); i < end; i++ {
		if owner := replay.owner(a.diagnostics[i].Pos); owner != nil && forgotten[owner] {
			drop[i] = true
			a.forgetReported(a.diagnostics[i])
		}
	}
	if len(drop) == 0 {
		return
	}
	kept := make([]Diagnostic, 0, len(a.diagnostics)-len(drop))
	for i, diagnostic := range a.diagnostics {
		if !drop[i] {
			kept = append(kept, diagnostic)
		}
	}
	a.diagnostics = kept
	if r != nil {
		r.rebaseWindows(drop)
		r.bodyEnd -= len(drop)
	}
}

// forgetReported lets a dropped diagnostic be reported again.
func (a *Analyzer) forgetReported(dropped Diagnostic) {
	delete(a.reportedDiagnostics, diagnosticIdentity{Pos: dropped.Pos, Severity: dropped.Severity, Message: dropped.Message})
	delete(a.warnOnceSeen, siteMessageKey(dropped.Pos, dropped.Message))
	delete(a.deprecatedSeen, siteMessageKey(dropped.Pos, dropped.Message))
}

// siteMessageKey names a message at its place in the source.
func siteMessageKey(pos lexer.Pos, message string) string {
	return fmt.Sprintf("%s:%d:%d:%s", pos.File, pos.Line, pos.Col, message)
}

// owner is the last declaration of any kind that begins at or before pos, so a constant's
// diagnostic does not go with the function above it.
func (replay *bodyReplay) owner(pos lexer.Pos) ast.Decl {
	if replay.owners == nil {
		replay.owners = map[string][]ast.Decl{}
		add := func(decl ast.Decl) { replay.owners[decl.Pos().File] = append(replay.owners[decl.Pos().File], decl) }
		for _, scoped := range replay.decls {
			add(scoped.Decl)
			if _, isFunction := scoped.Decl.(*ast.FuncDecl); !isFunction {
				for _, fn := range bodyFunctions(scoped.Decl) {
					add(fn)
				}
			}
		}
		for _, declarations := range replay.owners {
			sort.SliceStable(declarations, func(i, j int) bool { return declarations[i].Pos().Line < declarations[j].Pos().Line })
		}
	}
	declarations := replay.owners[pos.File]
	i := sort.Search(len(declarations), func(i int) bool { return declarations[i].Pos().Line > pos.Line })
	if i == 0 {
		return nil
	}
	return declarations[i-1]
}
