package semantic

import "elisacore/src/ast"

// The store scan and the store-flow summaries read the bodies of other functions. Analysing a
// body types its expressions and rewrites its syntax in place, so a reader must know which state
// it sees. Outside a cycle that is settled by the schedule: a callee is finished before its
// callers start. Members of a cycle have no such order. Large cycles are dealt to workers in
// chunks, and a worker that happened to run a member would read its finished body while another
// worker reads the untouched one, so the verdict for the same call depended on the deal.
//
// While a worker analyses a member of a cycle, storeScanDecl therefore answers every member of
// that cycle with a view: a copy of the syntax as it was before any body was analysed, made when
// the worker enters the cycle. Views carry no expression types; storeScanExprType types them from
// declarations. Once the cycle is complete, its callers read the finished bodies. Views and
// finished bodies are different declarations, so no summary memoized from one is reused for the
// other.

// storeScanCycleNone is the cycle of a worker that analyses no member of any cycle.
const storeScanCycleNone = 0

// storeScanCycles is the part of a worker's state that serves cycle views.
type storeScanCycles struct {
	// cycleOf numbers the cycle of each declaration that lies on one, from 1. It is shared by
	// all workers and never written after planning.
	cycleOf map[*ast.FuncDecl]int
	// current is the cycle whose member the worker is analysing.
	current int
	views   map[*ast.FuncDecl]*storeScanCycleView
}

type storeScanCycleView struct {
	decl *ast.FuncDecl
	// read is set when a scan first asks for the view, whose calls are resolved then.
	read bool
}

// storeScanCycleNumbers numbers the groups of functions that can be scanned before all their
// members are finished: the functions of one scheduling component with a call between them.
func storeScanCycleNumbers(graph *bodyGraph, bodies []scopedDecl, components [][]int) map[*ast.FuncDecl]int {
	componentOf := map[*ast.FuncDecl]int{}
	for number, component := range components {
		for _, body := range component {
			for _, function := range bodyFunctions(bodies[body].Decl) {
				componentOf[function] = number + 1
			}
		}
	}
	related := map[int]bool{}
	for index, function := range graph.functions {
		if graph.funcRecursive[index] {
			related[componentOf[function]] = true
		}
		for _, dependency := range graph.functionDeps[index] {
			if componentOf[graph.functions[dependency]] == componentOf[function] {
				related[componentOf[function]] = true
			}
		}
	}
	for function, number := range componentOf {
		if !related[number] {
			delete(componentOf, function)
		}
	}
	return componentOf
}

// cycleMembers lists the functions of the scheduling component unit belongs to.
func (s *bodySchedule) cycleMembers(unit int) []*ast.FuncDecl {
	var members []*ast.FuncDecl
	for _, sibling := range s.sccUnits[s.sccOf[unit]] {
		members = append(members, s.funcs[sibling]...)
	}
	return members
}

// enterStoreScanCycle prepares the worker to analyse a unit of functions. Entering a cycle makes
// the views of all its members, before any of their bodies is analysed by this worker.
func (a *Analyzer) enterStoreScanCycle(functions, members []*ast.FuncDecl) {
	cycles := &a.parallel.storeScanCycles
	cycles.current = storeScanCycleNone
	for _, function := range functions {
		if number := cycles.cycleOf[function]; number != storeScanCycleNone {
			cycles.current = number
			break
		}
	}
	if cycles.current == storeScanCycleNone {
		return
	}
	if cycles.views == nil {
		cycles.views = map[*ast.FuncDecl]*storeScanCycleView{}
	}
	for _, member := range members {
		if cycles.views[member] != nil {
			continue
		}
		if decl := a.copyForView(member, member); decl != nil {
			cycles.views[member] = &storeScanCycleView{decl: decl}
		}
	}
}

// copyForView copies source as a view of member, nil when it cannot be copied.
func (a *Analyzer) copyForView(member, source *ast.FuncDecl) *ast.FuncDecl {
	decl := a.parallel.copyDecl(source)
	if decl != nil {
		a.parallel.original[decl] = member
		a.rekeyFuncDeclEntries(member, decl, false)
	}
	return decl
}

// leaveStoreScanCycle ends the unit: whatever the worker reads next is finished.
func (a *Analyzer) leaveStoreScanCycle() {
	a.parallel.storeScanCycles.current = storeScanCycleNone
}

// storeScanDecl is the declaration a store scan or store-flow summary reads for decl: its view
// while the worker analyses the same cycle, and its finished declaration otherwise.
func (a *Analyzer) storeScanDecl(decl *ast.FuncDecl) *ast.FuncDecl {
	p := a.parallel
	if p == nil || decl == nil || len(p.storeScanCycles.cycleOf) == 0 {
		return a.readDecl(decl)
	}
	cycles := &p.storeScanCycles
	original := a.canonicalFuncDecl(decl)
	number := cycles.cycleOf[original]
	if number == storeScanCycleNone {
		return a.readDecl(decl)
	}
	if number != cycles.current {
		// A view met in a memoized call graph outlives its cycle; the cycle is complete now.
		return a.readDecl(original)
	}
	if view := cycles.views[original]; view != nil {
		if !view.read {
			view.read = true
			a.resolveCallsOfView(original, view)
		}
		a.addProofReportOrigin(view.decl)
		return view.decl
	}
	return a.readDecl(decl)
}
