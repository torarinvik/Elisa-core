package semantic

import (
	"reflect"

	"elisacore/src/ast"
)

// Facts that a caller's checks read out of a callee's body.
//
// A call check asks what the callee does with its arguments: which one it stores into which,
// what its result keeps of them, what it writes through them. None of this stands in the
// callee's type, so an edit of the body alone can make an unchanged caller wrong, or right
// again. A caller only asks about the functions that it calls itself. An update therefore
// compares these facts for every body that it replaces and analyzes the callers again when
// one differs.
type calleeFacts struct {
	flow    *storeFlowSummary
	origins storageViewReturnOriginSummary // of a returned view
	// By parameter.
	returned     []storeMode
	returnsReads []bool
	written      []bool
	views        []storageViewCalleeWrites
	// By source and target parameter.
	stored       [][]storeMode
	storedInHeld [][]storeMode // in what the target holds, also of what itself holds
	programLived [][]bool
}

// calleeFactsOf reads the facts about fn from its analyzed body.
func (a *Analyzer) calleeFactsOf(fn *ast.FuncDecl) calleeFacts {
	facts := calleeFacts{flow: a.storeFlowKindsFor(fn), origins: *a.storageViewReturnOriginsFor(fn, 0)}
	for source := range fn.Params {
		facts.returned = append(facts.returned, a.calleeReturnModeOf(fn, source, map[storeScanKey]bool{}))
		facts.returnsReads = append(facts.returnsReads, a.calleeReturnsNothingWritableFrom(fn, source, map[storeScanKey]bool{}))
		facts.written = append(facts.written, a.storeScanParamMayBeWritten(fn, source))
		facts.views = append(facts.views, a.storageViewCalleeWritesFor([]*ast.FuncDecl{fn}, source))
		stored := make([]storeMode, len(fn.Params))
		storedInHeld := make([]storeMode, len(fn.Params))
		programLived := make([]bool, len(fn.Params))
		for target := range fn.Params {
			if facts.flow != nil && !facts.flow.reaches(source, target) {
				continue
			}
			storedInHeld[target] = a.calleeStoreModeInto(fn, source, storeScanPartsHeldBy(target))
			if source == target {
				continue
			}
			stored[target] = a.calleeStoreModeInto(fn, source, target)
			if len(a.programRegions) != 0 && (stored[target] == storeElements || stored[target] == storeViews) {
				programLived[target] = a.calleeStoresProgramLivedElements(fn, source, target, map[storeScanKey]bool{})
			}
		}
		facts.stored = append(facts.stored, stored)
		facts.storedInHeld = append(facts.storedInHeld, storedInHeld)
		facts.programLived = append(facts.programLived, programLived)
	}
	return facts
}

// calleeFactsByFunction reads the facts about the functions whose bodies an update replaces.
func (r *RetainedAnalysis) calleeFactsByFunction(a *Analyzer, functions []*ast.FuncDecl) map[*ast.FuncDecl]calleeFacts {
	probe := a.beginProofReportProbe()
	defer probe.restore()
	current := a.currentFuncDecl
	a.currentFuncDecl, a.storeLivedCache = nil, nil
	defer func() { a.currentFuncDecl, a.storeLivedCache = current, nil }()
	facts := make(map[*ast.FuncDecl]calleeFacts, len(functions))
	for _, fn := range functions {
		if fn != nil && len(fn.Params) != 0 && len(fn.Body) != 0 {
			facts[fn] = a.calleeFactsOf(fn)
		}
	}
	return facts
}

// noteChangedCalleeFacts records the functions whose facts differ from those before the update.
func (r *RetainedAnalysis) noteChangedCalleeFacts(a *Analyzer, before map[*ast.FuncDecl]calleeFacts) {
	functions := make([]*ast.FuncDecl, 0, len(before))
	for fn := range before {
		functions = append(functions, fn)
	}
	r.calleeFactsChanged = map[*ast.FuncDecl]bool{}
	for fn, current := range r.calleeFactsByFunction(a, functions) {
		if !reflect.DeepEqual(before[fn], current) {
			r.calleeFactsChanged[fn] = true
		}
	}
}

// passOnChangedCalleeFacts records that the facts about caller may have changed with those
// about a function it calls. The facts of its last analysis are not kept, so every caller that
// is given storage of its own caller counts as changed.
func (r *RetainedAnalysis) passOnChangedCalleeFacts(a *Analyzer, callee, caller *ast.FuncDecl) {
	if r.calleeFactsChanged[callee] && a.takesCallerStorage(caller) {
		r.calleeFactsChanged[caller] = true
	}
}

// passOnWithinCycle does the same for the members of a call cycle that are analyzed again.
func (r *RetainedAnalysis) passOnWithinCycle(a *Analyzer, touched []*ast.FuncDecl, again map[*ast.FuncDecl]bool) {
	changed := false
	for _, fn := range touched {
		changed = changed || r.calleeFactsChanged[fn]
	}
	for fn := range again {
		if changed && a.takesCallerStorage(fn) {
			r.calleeFactsChanged[fn] = true
		}
	}
}

// forgetBodyScans drops what was remembered about function bodies, their calls included.
func (a *Analyzer) forgetBodyScans() {
	a.storeScanCache, a.storeScanWritableCache, a.storeScanAllocCache = nil, nil, nil
	a.storeScanFilledCache, a.storeScanTaintCache, a.storeScanProvisionalMemo = nil, nil, nil
	a.storeScanViewCache, a.storeScanScalarCache, a.storeScanBoundCache, a.storeScanReadOnlyCache = nil, nil, nil, nil
	a.storeScanCallWriteCache, a.storageViewReturnOrigins = nil, nil
	a.mutableLocalsCache, a.reassignedParamCache, a.privateFreshDArrayCache = nil, nil, nil
	a.forgetStoreScanBinderRows()
}

// forgetScansOf drops everything remembered about the bodies of functions and what followed from
// it for their callers.
func (a *Analyzer) forgetScansOf(functions []*ast.FuncDecl) {
	a.forgetBodyScans()
	a.invalidateStoreFlowSummariesFrom(functions)
	a.storeFlowSCC = nil
	for _, fn := range functions {
		delete(a.storeFlowBinderIndexes, fn)
		delete(a.storeScanIndexCache, fn)
	}
}

// takesCallerStorage reports whether fn has a parameter that can refer to its caller's storage.
func (a *Analyzer) takesCallerStorage(fn *ast.FuncDecl) bool {
	fnType := retainedFunctionType(a, fn)
	if fnType == nil {
		return true
	}
	for _, param := range fnType.Params {
		if _, reference := param.(*RefType); reference || typeCarriesRegionStorage(param) ||
			a.typeCanContainRegionRefs(param, map[string]bool{}) || a.typeCarriesBorrowedStorage(param, map[Type]bool{}) || containsTypeParam(param) {
			return true
		}
	}
	return false
}
