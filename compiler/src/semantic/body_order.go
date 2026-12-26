package semantic

import (
	"math"
	"sort"

	"elisacore/src/ast"
)

// The order in which one analyzer takes the declarations of a program.
//
// What a caller learns of a callee whose body is not analyzed yet is more cautious: the calls
// in that body are not resolved, so a call that only passes a parameter on looks like one that
// stores its arguments. Callees therefore come first wherever bodies are analyzed, whatever
// order they are written in. Diagnostics and work lists are put back into the written order.

// declaresBody reports a declaration that is analyzed with the bodies. Laws are read through
// refinement types and aliases the call graph does not see, so they are settled before.
func declaresBody(decl ast.Decl) bool {
	switch n := decl.(type) {
	case *ast.FuncDecl:
		return !n.IsLaw
	case *ast.ImplDecl:
		return true
	}
	return false
}

// analysisStep is a part of the program that is analyzed without a stop: one declaration, or
// the bodies of a group of functions that call each other.
type analysisStep struct {
	Places []int // in the list of declarations
	// Recursive holds the functions of the step if they call themselves or each other.
	Recursive []*ast.FuncDecl
}

// calleesFirst lists the steps in which to analyze decls: what has no body as written, then the
// bodies, callees before callers. It also returns the functions that need a first summary
// before any of them is analyzed, since they have no such order among themselves.
func calleesFirst(decls []scopedDecl) (steps []analysisStep, cyclic map[*ast.FuncDecl]bool) {
	var bodies []scopedDecl
	var places []int
	for place, scoped := range decls {
		if declaresBody(scoped.Decl) {
			bodies, places = append(bodies, scoped), append(places, place)
		} else {
			steps = append(steps, analysisStep{Places: []int{place}})
		}
	}
	plan := planBodySchedule(bodies, 1)
	for group := range len(plan.sccUnits) { // numbered from callees to callers
		units := plan.sccUnits[group]
		step := analysisStep{}
		for _, unit := range units {
			for _, body := range plan.units[unit] {
				step.Places = append(step.Places, places[body])
			}
		}
		for _, fn := range plan.cycleMembers(units[0]) {
			if plan.scanCycles[fn] != storeScanCycleNone {
				step.Recursive = append(step.Recursive, fn)
			}
		}
		sort.Ints(step.Places)
		steps = append(steps, step)
	}
	return steps, plan.cyclic
}

// analyzeStep analyzes the declarations of one step and notes in spans what each of them
// reported, by its place. A group is analyzed like a program of its own, as the
// workers of a full analysis do it: its members read each other as they were written, which
// no order of them would achieve.
func (a *Analyzer) analyzeStep(decls []scopedDecl, step analysisStep, spans []diagnosticSpan) {
	if len(step.Places) == 1 {
		place, from := step.Places[0], len(a.diagnostics)
		a.analyzeScopedDecl(decls[place])
		spans[place] = diagnosticSpan{From: from, To: len(a.diagnostics)}
	} else {
		group := make([]scopedDecl, len(step.Places))
		for i, place := range step.Places {
			group[i] = decls[place]
		}
		for i, span := range a.analyzeDeclsParallel(group, 1) {
			spans[step.Places[i]] = span
		}
	}
	if len(step.Recursive) != 0 {
		// Scans of calls within the group met bodies that were not finished.
		a.forgetScansOf(step.Recursive)
	}
}

// diagnosticSpan is what one declaration reported: the diagnostics from From up to To.
type diagnosticSpan struct{ From, To int }

// putBackInWrittenOrder sorts what the analysis of decls in the order given by calleesFirst
// appended: the diagnostics from start on, of which spans holds the part of each declaration,
// the windows of a retained analysis into them, and the lists of analyzed functions.
func (a *Analyzer) putBackInWrittenOrder(decls []scopedDecl, spans []diagnosticSpan, start int) {
	reported := append([]Diagnostic(nil), a.diagnostics[start:]...)
	sorted := a.diagnostics[:start]
	moved := map[*ast.FuncDecl]int{}
	written := map[*ast.FuncDecl]int{}
	take := func(place int) {
		span := spans[place]
		by := len(sorted) - span.From
		for _, fn := range bodyFunctions(decls[place].Decl) {
			moved[fn], written[fn] = by, len(written)
		}
		sorted = append(sorted, reported[span.From-start:span.To-start]...)
	}
	for _, bodies := range []bool{false, true} {
		for place, scoped := range decls {
			if declaresBody(scoped.Decl) == bodies {
				take(place)
			}
		}
	}
	a.diagnostics = sorted
	if a.retained != nil {
		for fn, window := range a.retained.windows {
			if by, known := moved[fn]; known {
				a.retained.windows[fn] = [2]int{window[0] + by, window[1] + by}
			}
		}
	}
	place := func(fn *ast.FuncDecl) int {
		if at, known := written[fn]; known {
			return at
		}
		return math.MaxInt
	}
	sort.SliceStable(a.annotatedFuncs, func(i, j int) bool {
		return place(a.annotatedFuncs[i].Decl) < place(a.annotatedFuncs[j].Decl)
	})
	sort.SliceStable(a.returnBorrowLateFrames, func(i, j int) bool {
		return place(a.returnBorrowLateFrames[i].frame.fn) < place(a.returnBorrowLateFrames[j].frame.fn)
	})
}
