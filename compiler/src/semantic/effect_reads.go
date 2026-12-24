package semantic

import "elisacore/src/ast"

// While bodies are analyzed, a function shows only the effects that its declaration names
// and those that were inferred so far. An analysis that decides something from them, such
// as whether two calls give the same result, whether a promise is kept or whether a call
// may keep a reference, notes what it saw. Once the effects of the whole program are
// known, recheckFunctionEffects analyzes again every body that saw something else.

// effectReads holds, by the name of the function that was read, the row it showed.
type effectReads map[string]effectRead

type effectRead struct {
	row   permissionRowSnapshot
	mixed bool // the row changed between two reads, so no single row explains the analysis
}

// noteEffects records that the analysis of the current body decides something from the
// effects of the function with this type.
func (a *Analyzer) noteEffects(callee *FuncType) {
	if callee == nil || callee.Name == "" {
		return
	}
	a.noteEffectsFor(a.currentFuncDecl, callee)
}

func (a *Analyzer) noteEffectsFor(reader *ast.FuncDecl, callee *FuncType) {
	reads := a.effectReads[reader]
	if reads == nil {
		reads = effectReads{}
		if a.effectReads == nil {
			a.effectReads = map[*ast.FuncDecl]effectReads{}
		}
		a.effectReads[reader] = reads
	}
	seen, known := reads[callee.Name]
	if !known {
		reads[callee.Name] = effectRead{row: snapshotPermissionRow(callee)}
	} else if !seen.mixed && !seen.row.same(callee) {
		seen.mixed = true
		reads[callee.Name] = seen
	}
}

// noteDeclaredEffects is noteEffects for a declaration.
func (a *Analyzer) noteDeclaredEffects(decl *ast.FuncDecl) {
	if sym, ok := a.symbolForFuncDecl(decl); ok && sym != nil {
		if fnType, ok := sym.Type.(*FuncType); ok {
			a.noteEffects(fnType)
		}
	}
}

// judgingEffectsOf runs analyze, which analyzes an expression that may not have every
// effect; the caller looks at the effects it added. Each call in it notes what it showed.
func (a *Analyzer) judgingEffectsOf(analyze func() Type) Type {
	saved := a.judgingEffects
	a.judgingEffects = true
	defer func() { a.judgingEffects = saved }()
	return analyze()
}

// notePromises records the effects of a function itself where its declaration or an
// unproven loop makes the analysis judge them as a whole.
func (a *Analyzer) notePromises(fn *ast.FuncDecl, fnType *FuncType) {
	promises := fn.IsLaw || len(fn.Fulfills) != 0 || funcHasAnnotation(fn, "hot") || funcHasAnnotation(fn, "noalloc") || funcHasAnnotation(fn, "nolock")
	if a.enforceProgressSafety && a.currentProgressSummary != nil {
		for _, obligation := range a.currentProgressSummary.Obligations {
			promises = promises || !obligation.Discharged
		}
	}
	if promises {
		a.noteEffectsFor(fn, fnType)
	}
}

// sawOtherEffects reports whether the analysis of reader rested on a row that is not the
// one its function has now.
func (index *functionValueIndex) sawOtherEffects(reader *ast.FuncDecl) bool {
	for name, seen := range index.analyzer.effectReads[reader] {
		if seen.mixed {
			return true
		}
		for _, row := range index.named[name] {
			if !seen.row.same(row) {
				return true
			}
		}
	}
	return false
}

// forgetEffectAnswers drops the remembered answers about functions that rest on effects.
func (a *Analyzer) forgetEffectAnswers() {
	a.sviewFrameWriteFreeCache = nil
	a.sviewFrameGhostReadsCache = nil
	a.definingEquationCache = nil
	a.viewEquationCache = nil
	a.aggregateEquationEligibleMemo = nil
	a.lemmaTerminationCache = nil
}
