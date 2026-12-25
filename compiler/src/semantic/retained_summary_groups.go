package semantic

import (
	"sort"

	"elisacore/src/ast"
)

// Summaries of functions that call each other, derived as a full analysis derives them.
//
// Such functions have no order in which every callee comes first. A full analysis infers a
// first summary of each member from nothing (precomputeSharedCalleeFacts) and then analyzes
// each body once. An update that analyzes one member against the finished summaries of the
// others goes a step further than that, and the summaries grow with each step. So an update
// that touches a group forgets the summaries of all its members and takes the same steps in
// the same order. Only functions outside the group keep what the store holds.

// retainedSummaryGroups is the plan that a full analysis of the edited program would follow.
type retainedSummaryGroups struct {
	retained *RetainedAnalysis
	analyzer *Analyzer
	bodies   []scopedDecl
	plan     *bodySchedule
	replay   *retainedSummaryReplay
}

func (r *RetainedAnalysis) planSummaryGroups(a *Analyzer, sourceOrder []ast.Decl, replay *retainedSummaryReplay) *retainedSummaryGroups {
	groups := &retainedSummaryGroups{retained: r, analyzer: a, replay: replay}
	for _, scoped := range r.declsAsWritten(sourceOrder) {
		switch declaration := scoped.Decl.(type) {
		case *ast.FuncDecl:
			if !declaration.IsLaw {
				groups.bodies = append(groups.bodies, scoped)
			}
		case *ast.ImplDecl:
			groups.bodies = append(groups.bodies, scoped)
		}
	}
	groups.plan = planBodySchedule(groups.bodies, 1)
	return groups
}

// declsAsWritten lists the declarations as a full analysis would meet them. r.decls ends with
// the declarations that updates added.
func (r *RetainedAnalysis) declsAsWritten(sourceOrder []ast.Decl) []scopedDecl {
	writtenAt := make(map[retainedDeclPosition]int, len(sourceOrder))
	for place, decl := range sourceOrder {
		pos := decl.Pos()
		writtenAt[retainedDeclPosition{pos.File, pos.Line, pos.Col}] = place
	}
	places := make(map[ast.Decl]int, len(r.decls))
	last := 0
	for _, scoped := range r.decls {
		pos := scoped.Decl.Pos()
		if place, written := writtenAt[retainedDeclPosition{pos.File, pos.Line, pos.Col}]; written {
			last = place
		}
		places[scoped.Decl] = last // a derived declaration stays behind its neighbor
	}
	ordered := append([]scopedDecl(nil), r.decls...)
	sort.SliceStable(ordered, func(i, j int) bool { return places[ordered[i].Decl] < places[ordered[j].Decl] })
	return ordered
}

// inCallOrder calls visit for each group of functions, callees first. cyclic says that the
// members have no such order among themselves.
func (groups *retainedSummaryGroups) inCallOrder(visit func(group int, members []*ast.FuncDecl, cyclic bool)) {
	for group := 0; group < len(groups.plan.sccUnits); group++ {
		members := groups.plan.cycleMembers(groups.plan.sccUnits[group][0])
		visit(group, members, len(members) > 1 || len(members) == 1 && groups.plan.cyclic[members[0]])
	}
}

// outside lists the affected functions that no group holds: laws, which a full analysis
// settles before all others.
func (groups *retainedSummaryGroups) outside(affected map[*ast.FuncDecl]bool) []*ast.FuncDecl {
	held := map[*ast.FuncDecl]bool{}
	for _, functions := range groups.plan.funcs {
		for _, fn := range functions {
			held[fn] = true
		}
	}
	var outside []*ast.FuncDecl
	for fn := range affected {
		if !held[fn] {
			outside = append(outside, fn)
		}
	}
	sort.Slice(outside, func(i, j int) bool {
		left, right := outside[i].Pos(), outside[j].Pos()
		if left.File != right.File {
			return left.File < right.File
		}
		return left.Offset < right.Offset
	})
	return outside
}

// analyzeAgain derives the summaries of a group anew. The bodies in again are analyzed; the
// other members call none of them and keep their results, which the group sees when a full
// analysis would let it.
func (groups *retainedSummaryGroups) analyzeAgain(group int, members []*ast.FuncDecl, again map[*ast.FuncDecl]bool) {
	a := groups.analyzer
	finished := map[*ast.FuncDecl]retainedFunctionResult{}
	for _, fn := range members {
		if fn.Body == nil {
			continue
		}
		if again[fn] {
			groups.replay.forget(a, scopedDecl{Decl: fn})
		}
		finished[fn] = takeFunctionResult(a, fn)
		forgetFunctionResult(a, fn, again[fn])
	}
	a.forgetReturnBorrowQueries()
	parts := [][]*ast.FuncDecl{members}
	if parallelBodyWorkers() > 1 {
		// The parts of a large group are analyzed side by side, after a first summary of
		// each function was inferred. A single worker takes the bodies as they are written.
		parts = nil
		var bodies []scopedDecl
		for _, unit := range groups.plan.sccUnits[group] {
			parts = append(parts, groups.plan.funcs[unit])
			for _, body := range groups.plan.units[unit] {
				bodies = append(bodies, groups.bodies[body])
			}
		}
		a.precomputeSharedCalleeFacts(bodies, groups.plan.cyclic)
		// What the inference noted for single returns is scratch for the analysis of their bodies.
		for _, fn := range members {
			walkFunctionReturns(fn.Body, func(ret *ast.ReturnStmt) {
				delete(a.returnElementStmtStates, ret)
				a.clearReturnElementStmtUnknown(ret)
			})
		}
	}
	inferred := map[*ast.FuncDecl]retainedFunctionResult{}
	for fn := range finished {
		inferred[fn] = takeFunctionResult(a, fn)
	}
	for _, part := range parts {
		// Each part sees its own members finished, and what was inferred of the others.
		for _, fn := range part {
			if again[fn] {
				if scoped, live := groups.retained.retainedScopedFunction(fn); live && fn.Body != nil {
					groups.retained.analyzeSummaryDependentFunction(a, fn, scoped, groups.replay)
				}
			} else if result, kept := finished[fn]; kept {
				result.publish(a, fn)
			}
		}
		for _, fn := range part {
			if _, kept := finished[fn]; kept {
				finished[fn] = takeFunctionResult(a, fn)
			}
		}
		for fn, result := range inferred {
			result.publish(a, fn)
		}
		a.forgetReturnBorrowQueries()
	}
	for fn, result := range finished {
		result.publish(a, fn)
	}
}

// retainedFunctionResult is what the analysis of a body tells its callers.
type retainedFunctionResult struct {
	inferred       retainedInferredFunctionSummary
	elements       summarySnapshot
	borrowAnalyzed bool
	borrow         returnBorrowFlow
	borrowKnown    bool
}

func takeFunctionResult(a *Analyzer, fn *ast.FuncDecl) retainedFunctionResult {
	result := retainedFunctionResult{elements: a.snapshotSummary(fn), borrowAnalyzed: a.returnBorrowFuncAnalyzed[fn]}
	result.inferred, _ = retainedFunctionSummary(a, fn)
	result.borrow, result.borrowKnown = a.returnBorrowFuncSummaries[fn]
	return result
}

func (result retainedFunctionResult) publish(a *Analyzer, fn *ast.FuncDecl) {
	if fnType := retainedFunctionType(a, fn); fnType != nil {
		result.inferred.publish(fnType)
	}
	publishFunctionFact(&a.returnElementSummaries, fn, result.elements.ret, result.elements.hasReturn)
	publishFunctionFact(&a.ambientFillAnalyzed, fn, true, result.elements.analyzed)
	publishFunctionFact(&a.ambientFillFresh, fn, true, result.elements.fresh)
	publishFunctionFact(&a.ambientFillFreshParams, fn, result.elements.freshParams, result.elements.freshParams != nil)
	publishFunctionFact(&a.returnBorrowFuncAnalyzed, fn, true, result.borrowAnalyzed)
	publishFunctionFact(&a.returnBorrowFuncSummaries, fn, result.borrow, result.borrowKnown)
}

func publishFunctionFact[Fact any](facts *map[*ast.FuncDecl]Fact, fn *ast.FuncDecl, fact Fact, known bool) {
	if !known {
		delete(*facts, fn)
		return
	}
	if *facts == nil {
		*facts = map[*ast.FuncDecl]Fact{}
	}
	(*facts)[fn] = fact
}

// forgetFunctionResult leaves fn as its declaration does. Its sinks are inferred once and
// for all before any body is analyzed, so they only go with the body.
func forgetFunctionResult(a *Analyzer, fn *ast.FuncDecl, withSinks bool) {
	fnType := retainedFunctionType(a, fn)
	if fnType == nil {
		return
	}
	declared := retainedInferredFunctionSummary{
		freshReturnShapeParams: knownFreshReturnShapeParams(fnType.Name, fnType.Return),
		regionPolymorphic:      fnType.RegionPolymorphic,
	}
	if fn.ReturnRegion != "" {
		declared.returnProvenance, declared.returnProvenanceKnown = fnType.ReturnProvenance, fnType.ReturnProvenanceKnown
	}
	if !withSinks {
		declared.sinkParams, declared.sinkParamsKnown = fnType.SinkParams, fnType.SinkParamsKnown
	}
	retainedFunctionResult{inferred: declared}.publish(a, fn)
	delete(a.returnBorrowCycleAssume, fn)
}

// forgetReturnBorrowQueries drops the cached queries, which can rest on summaries that are
// replaced now.
func (a *Analyzer) forgetReturnBorrowQueries() {
	a.returnBorrowRootMemos = nil
	a.returnBorrowRootMemosFor = nil
	a.returnBorrowQueryMemo = nil
	a.returnBorrowCutLog = nil
}

// retainedSummaryTableLimit is how many field tables of summaries one update may instantiate.
// A full analysis of the compiler instantiates between 32 and 65 thousand and an ordinary
// update a few hundred, so an update that needs this many costs more than a full analysis.
var retainedSummaryTableLimit = 1 << 18

// summaryWork counts the field tables that an update instantiates.
type summaryWork struct {
	tables int
	limit  int // 0 outside an update, where nothing is counted
}

// spend counts one table and reports whether it may still be instantiated.
func (work *summaryWork) spend() bool {
	if work.limit != 0 && work.tables <= work.limit {
		work.tables++
	}
	return !work.exhausted()
}

func (work *summaryWork) exhausted() bool { return work.limit != 0 && work.tables > work.limit }
