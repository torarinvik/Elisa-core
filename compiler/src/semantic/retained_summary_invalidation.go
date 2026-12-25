package semantic

import (
	"reflect"
	"slices"

	"elisacore/src/ast"
)

// retainedInferredFunctionSummary is the body-derived part of a function type
// that can affect callers. Keep the snapshot independent of the mutable type:
// a retained update rewrites these fields in place.
type retainedInferredFunctionSummary struct {
	returnProvenance             regionRefState
	returnProvenanceKnown        bool
	returnBorrowedOwnerRefs      borrowedOwnerRefSummary
	returnBorrowedOwnerRefsKnown bool
	returnIsolation              ReturnIsolationSummary
	returnIsolationKnown         bool
	sinkParams                   []bool
	sinkParamsKnown              bool
	freshReturnShapeParams       []string
	returnsOwnedRegion           bool
	regionPolymorphic            bool
}

func snapshotRetainedInferredFunctionSummary(ft *FuncType) (retainedInferredFunctionSummary, bool) {
	if ft == nil {
		return retainedInferredFunctionSummary{}, false
	}
	isolation := ft.ReturnIsolation
	isolation.AliasLocations = append([]string(nil), isolation.AliasLocations...)
	isolation.AliasParamIndices = append([]int(nil), isolation.AliasParamIndices...)
	isolation.AliasMutableParamIndices = append([]int(nil), isolation.AliasMutableParamIndices...)
	return retainedInferredFunctionSummary{
		returnProvenance:             cloneRegionRefState(ft.ReturnProvenance),
		returnProvenanceKnown:        ft.ReturnProvenanceKnown,
		returnBorrowedOwnerRefs:      cloneBorrowedOwnerRefSummary(ft.ReturnBorrowedOwnerRefs),
		returnBorrowedOwnerRefsKnown: ft.ReturnBorrowedOwnerRefsKnown,
		returnIsolation:              isolation,
		returnIsolationKnown:         ft.ReturnIsolationKnown,
		sinkParams:                   append([]bool(nil), ft.SinkParams...),
		sinkParamsKnown:              ft.SinkParamsKnown,
		freshReturnShapeParams:       append([]string(nil), ft.FreshReturnShapeParams...),
		returnsOwnedRegion:           ft.ReturnsOwnedRegion,
		regionPolymorphic:            ft.RegionPolymorphic,
	}, true
}

func (s retainedInferredFunctionSummary) equal(other retainedInferredFunctionSummary) bool {
	return reflect.DeepEqual(s, other)
}

// publish makes fnType say what the summary holds.
func (s retainedInferredFunctionSummary) publish(fnType *FuncType) {
	fnType.ReturnProvenance, fnType.ReturnProvenanceKnown = s.returnProvenance, s.returnProvenanceKnown
	fnType.ReturnBorrowedOwnerRefs, fnType.ReturnBorrowedOwnerRefsKnown = s.returnBorrowedOwnerRefs, s.returnBorrowedOwnerRefsKnown
	fnType.ReturnIsolation, fnType.ReturnIsolationKnown = s.returnIsolation, s.returnIsolationKnown
	fnType.SinkParams, fnType.SinkParamsKnown = s.sinkParams, s.sinkParamsKnown
	fnType.FreshReturnShapeParams = s.freshReturnShapeParams
	fnType.ReturnsOwnedRegion = s.returnsOwnedRegion
	fnType.RegionPolymorphic = s.regionPolymorphic
}

func (r *RetainedAnalysis) snapshotReturnBorrowInvalidationSummaries(a *Analyzer) map[*ast.FuncDecl]retainedInferredFunctionSummary {
	if r == nil || a == nil || len(r.rbInvalid) == 0 {
		return nil
	}
	before := make(map[*ast.FuncDecl]retainedInferredFunctionSummary, len(r.rbInvalid))
	for fn := range r.rbInvalid {
		if sym := a.funcDeclSymbols[fn]; sym != nil {
			if ft, ok := sym.Type.(*FuncType); ok {
				if summary, known := snapshotRetainedInferredFunctionSummary(ft); known {
					before[fn] = summary
				}
			}
		}
	}
	return before
}

// reanalyzeReturnBorrowSummaryCallers refreshes function types that consumed a
// changed return-borrow summary. Changed recursive bodies enter their current
// group even when the first summary comparison is masked by the old recursive
// assumption; other callers are reanalyzed only when a summary changes.
func (r *RetainedAnalysis) reanalyzeReturnBorrowSummaryCallers(a *Analyzer, before map[*ast.FuncDecl]retainedInferredFunctionSummary, sourceOrder []ast.Decl, declarationDiagnostics int, inventory *retainedPermissionInventory) {
	if r == nil || a == nil || len(before) == 0 || len(r.rbInvalid) == 0 {
		return
	}
	changedSummary := map[*ast.FuncDecl]bool{}
	var roots []*ast.FuncDecl
	for _, fn := range r.rbChanged {
		old, hadOld := before[fn]
		current, hasCurrent := retainedFunctionSummary(a, fn)
		if !hadOld || !hasCurrent || !old.equal(current) || r.calleeFactsChanged[fn] {
			changedSummary[fn] = true
			roots = append(roots, fn)
		}
	}
	rootSet := make(map[*ast.FuncDecl]bool, len(roots))
	for _, fn := range roots {
		rootSet[fn] = true
	}
	// A changed recursive body can appear to keep its old summary when its first
	// ordinary body pass reads that same old summary at the recursive call. Force
	// its current group through a fresh start before using equality as a cutoff.
	for _, fn := range r.rbChanged {
		if rootSet[fn] || !retainedSummaryMayCarryBorrowedOutput(a, fn) || !a.funcIsCyclic(fn) {
			continue
		}
		changedSummary[fn] = true
		roots = append(roots, fn)
		rootSet[fn] = true
	}
	if len(roots) == 0 {
		return
	}
	// Rebuild the complete candidate-call graph from the current typed declarations.
	// rbDeps only records summaries actually consulted by the previous pass; a body
	// edit can add or remove an edge before its owner has queried that summary again.
	// Using the analyzer's conservative may-call edges discovers newly closed SCCs
	// and drops stale edges from the old body at the same time. The closure then
	// follows only the calls each body resolved (retained_summary_callers.go), so a
	// function that merely shares a callee's name stays out of the affected set.
	r.rbCallers = r.currentReturnBorrowCallers(a)
	affected := r.resolvedReturnBorrowCallerClosure(a, roots)
	for fn := range affected {
		if r.rbInvalid[fn] {
			continue
		}
		// A newly discovered caller was not in the pre-edit invalidation closure.
		// Preserve its old dependency set for cutoff restoration, but force the late
		// pass and summary refresh to record dependencies from its reanalyzed body.
		r.rbInvalid[fn] = true
		if deps := r.rbDeps[fn]; deps != nil {
			r.rbStaleDeps[fn] = deps
			delete(r.rbDeps, fn)
		}
		if summary, known := retainedFunctionSummary(a, fn); known {
			before[fn] = summary
		}
	}
	r.LastStats.Invalidated = len(r.rbInvalid)
	replay := &retainedSummaryReplay{bodyReplay: bodyReplay{decls: r.decls, start: declarationDiagnostics}, inventory: inventory}
	groups := r.planSummaryGroups(a, sourceOrder, replay)
	cyclic := false
	groups.inCallOrder(func(_ int, members []*ast.FuncDecl, inCycle bool) {
		for _, fn := range members {
			cyclic = cyclic || inCycle && affected[fn]
		}
	})
	refresh := func() { r.reanalyzeSummaryDependentGroups(a, before, affected, changedSummary, groups) }
	if cyclic {
		r.perms.withDeclaredRowsAcrossSummaryCallers(a, inventory, refresh)
		return
	}
	refresh()
}

func retainedFunctionSummary(a *Analyzer, fn *ast.FuncDecl) (retainedInferredFunctionSummary, bool) {
	if a == nil || fn == nil {
		return retainedInferredFunctionSummary{}, false
	}
	return snapshotRetainedInferredFunctionSummary(retainedFunctionType(a, fn))
}

func retainedFunctionType(a *Analyzer, fn *ast.FuncDecl) *FuncType {
	symbol := a.funcDeclSymbols[fn]
	if symbol == nil {
		return nil
	}
	fnType, _ := symbol.Type.(*FuncType)
	return fnType
}

// retainedSummaryMayCarryBorrowedOutput covers the body-derived return facts
// compared by retainedInferredFunctionSummary. Unlike summaryRelevant, this
// includes direct reference and closure returns, not only reference-bearing
// containers and writable container parameters.
func retainedSummaryMayCarryBorrowedOutput(a *Analyzer, fn *ast.FuncDecl) bool {
	if a == nil || fn == nil {
		return false
	}
	sym := a.funcDeclSymbols[fn]
	if sym == nil {
		return false
	}
	fnType, ok := sym.Type.(*FuncType)
	if !ok || fnType == nil {
		return false
	}
	if fnType.Return != nil && !isVoidType(fnType.Return) &&
		(a.typeCanContainRegionRefs(fnType.Return, map[string]bool{}) ||
			a.typeCarriesBorrowedStorage(fnType.Return, map[Type]bool{}) ||
			valueTypeCarriesClosure(fnType.Return, map[Type]bool{}) || containsTypeParam(fnType.Return)) {
		return true
	}
	for _, param := range fnType.Params {
		if a.returnBorrowWritableParam(param) &&
			(a.typeCanContainRegionRefs(param, map[string]bool{}) ||
				a.typeCarriesBorrowedStorage(param, map[Type]bool{}) || containsTypeParam(param)) {
			return true
		}
	}
	return false
}

// reanalyzeSummaryDependentGroups follows changed summaries from callees to callers. A function
// whose callees kept their summaries keeps its own.
func (r *RetainedAnalysis) reanalyzeSummaryDependentGroups(a *Analyzer, before map[*ast.FuncDecl]retainedInferredFunctionSummary, affected, changedSummary map[*ast.FuncDecl]bool, groups *retainedSummaryGroups) {
	needsReanalysis := map[*ast.FuncDecl]bool{}
	follow := func(fn *ast.FuncDecl) {
		old, hadOld := before[fn]
		current, hasCurrent := retainedFunctionSummary(a, fn)
		changedSummary[fn] = !hadOld || !hasCurrent || !old.equal(current) || r.calleeFactsChanged[fn]
		if !changedSummary[fn] {
			return
		}
		for _, caller := range r.rbCallers[fn] {
			if affected[caller] {
				needsReanalysis[caller] = true
				r.passOnChangedCalleeFacts(a, fn, caller)
			}
		}
	}
	refresh := func(fn *ast.FuncDecl) {
		if needsReanalysis[fn] && !a.summaryWork.exhausted() {
			delete(needsReanalysis, fn)
			if scoped, live := r.retainedScopedFunction(fn); live && fn.Body != nil {
				r.reanalyzeSummaryDependentFunction(a, fn, scoped, groups.replay)
			}
		}
		follow(fn)
	}
	outside := groups.outside(affected)
	for _, fn := range outside {
		refresh(fn)
	}
	groups.inCallOrder(func(group int, members []*ast.FuncDecl, cyclic bool) {
		if !cyclic {
			for _, fn := range members {
				if affected[fn] {
					refresh(fn)
				}
			}
			return
		}
		var touched []*ast.FuncDecl
		for _, fn := range members {
			if affected[fn] && (changedSummary[fn] || needsReanalysis[fn]) {
				touched = append(touched, fn)
			}
		}
		if len(touched) == 0 || a.summaryWork.exhausted() {
			return
		}
		again := r.callersWithin(members, touched)
		r.passOnWithinCycle(a, touched, again)
		groups.analyzeAgain(group, members, again)
		for _, fn := range members {
			if again[fn] {
				follow(fn)
			}
		}
	})
	for _, fn := range outside {
		refresh(fn)
	}
}

// callersWithin is functions and those members that call one of them, directly or not.
func (r *RetainedAnalysis) callersWithin(members, functions []*ast.FuncDecl) map[*ast.FuncDecl]bool {
	inside := make(map[*ast.FuncDecl]bool, len(members))
	for _, fn := range members {
		inside[fn] = true
	}
	callers := map[*ast.FuncDecl]bool{}
	for work := append([]*ast.FuncDecl(nil), functions...); len(work) > 0; {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		if inside[fn] && !callers[fn] {
			callers[fn] = true
			work = append(work, r.rbCallers[fn]...)
		}
	}
	return callers
}

// implOf returns the impl that fn is a member of.
func (r *RetainedAnalysis) implOf(fn *ast.FuncDecl) *ast.ImplDecl {
	for _, scoped := range r.decls {
		if impl, ok := scoped.Decl.(*ast.ImplDecl); ok && slices.Contains(impl.Members, ast.ImplMember(fn)) {
			return impl
		}
	}
	return nil
}

func (r *RetainedAnalysis) retainedScopedFunction(fn *ast.FuncDecl) (scopedDecl, bool) {
	if r == nil || fn == nil {
		return scopedDecl{}, false
	}
	for _, sd := range r.decls {
		if sd.Decl == fn {
			return sd, true
		}
		for _, member := range bodyFunctions(sd.Decl) {
			if member == fn {
				return scopedDecl{Decl: fn, Namespace: sd.Namespace, Usings: sd.Usings, Private: sd.Private}, true
			}
		}
	}
	return scopedDecl{}, false
}

// retainedSummaryReplay is what the summary re-analyses of one update share.
type retainedSummaryReplay struct {
	bodyReplay
	inventory *retainedPermissionInventory
}

func (r *RetainedAnalysis) reanalyzeSummaryDependentFunction(a *Analyzer, fn *ast.FuncDecl, scoped scopedDecl, replay *retainedSummaryReplay) {
	replay.forget(a, scopedDecl{Decl: fn})
	r.analyzeSummaryDependentFunction(a, fn, scoped, replay)
}

// analyzeSummaryDependentFunction analyzes fn, whose last analysis is forgotten already.
func (r *RetainedAnalysis) analyzeSummaryDependentFunction(a *Analyzer, fn *ast.FuncDecl, scoped scopedDecl, replay *retainedSummaryReplay) {
	// Reanalyze this caller against the declaration rows used by a cold body pass.
	// A changed callee may already have a newly inferred effect row from the body
	// update, while cold body analysis sees its declaration row until the permission
	// solver runs. Let that solver publish transitive effects after all bodies have
	// been refreshed, rather than baking the temporary row into caller facts.
	if r.perms.summaryReanalyzed == nil {
		r.perms.summaryReanalyzed = map[*ast.FuncDecl]bool{}
	}
	r.perms.summaryReanalyzed[fn] = true
	r.perms.withInitialRowsUsingInventory(a, r.decls, replay.inventory, func() {
		if impl := r.implOf(fn); impl != nil && !impl.IsHandler {
			a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
				a.withImplNames(impl, func() { a.analyzeScopedDecl(scoped) })
			})
			return
		}
		a.analyzeScopedDecl(scoped)
	}, fn)
	r.bodyEnd = len(a.diagnostics)
}

// clearRetainedSummaryDependentExprFacts drops only facts owned by fn's current
// syntax before reanalysis. Recursive summary probing suppresses optimization
// fact writes, so otherwise a fact from the previous inferred callee summary can
// survive when the refreshed expression no longer has that fact.
func clearRetainedSummaryDependentExprFacts(a *Analyzer, fn *ast.FuncDecl) {
	if a == nil || fn == nil || a.exprFactsLen() == 0 {
		return
	}
	walkStoreScanNodes(funcScanStmts(fn), func(node any) {
		if expr, ok := node.(ast.Expr); ok {
			a.deleteExprFacts(expr)
		}
	})
}
