package semantic

import (
	"elisacore/src/ast"
	"fmt"
)

type retainedValueDependencyPlan struct {
	constLive                            [][2]*ast.ConstDecl
	addedConstPrepared, removedConstLive []ast.Decl
	addedTypePrepared                    []ast.Decl
	removedStructLive                    []scopedDecl
	splices                              []retainedSplice
}

// retainedValueDependencies plans declaration and body reanalysis for const and struct changes.
func (r *RetainedAnalysis) retainedValueDependencies(a *Analyzer, paired retainedDeclarationPairing, comparison retainedComparison, scratch *ast.File, newDecls []ast.Decl, removedLive []*ast.FuncDecl, splices []retainedSplice, pairedNew map[*ast.FuncDecl]*ast.FuncDecl, newTexts map[*ast.FuncDecl]funcComparisonText, spanOf func(ast.Decl) (string, string)) (retainedValueDependencyPlan, error) {
	constPairs := comparison.constPairs
	newSpans := comparison.newSpans
	addedConsts, removedConsts := paired.addedConsts, paired.removedConsts
	addedTypes, removedStructs := paired.addedTypes, paired.removedStructs
	// An edited const value: recheck direct users and callers of dependent value contracts.
	// Other declaration/signature dependencies retain their declaration-phase guard.
	var constLive [][2]*ast.ConstDecl // (live, scratch) per edited const
	var addedConstPrepared []ast.Decl
	var removedConstLive []ast.Decl
	var addedTypePrepared []ast.Decl
	var removedStructLive []scopedDecl
	if len(constPairs)+len(addedConsts)+len(removedConsts)+len(addedTypes)+len(removedStructs) != 0 {
		names := map[string]bool{}
		edited := map[ast.Decl]bool{}
		// An added function is declared after the added values and structs, so its signature
		// may name them.
		addedFunctions := map[ast.Decl]bool{}
		for _, fn := range comparison.added {
			addedFunctions[fn] = true
		}
		changedNames := map[string]bool{}
		for _, e := range constPairs {
			names[e[0].Name] = true
			changedNames[e[0].Name] = true
			edited[e[1]] = true
		}
		for _, d := range addedConsts {
			names[retainedValueDeclName(d)] = true
			edited[d] = true
		}
		for _, d := range removedConsts {
			names[retainedValueDeclName(d)] = true
		}
		for _, sd := range addedTypes {
			names[retainedTypeDeclName(sd)] = true
			edited[sd] = true
		}
		for _, sd := range removedStructs {
			names[sd.Name] = true
		}
		// An edited struct takes its fields anew after the additions, so it may name them.
		editedStructs := map[ast.Decl]bool{}
		for _, e := range comparison.structPairs {
			editedStructs[e[1]] = true
		}
		pat := retainedNamesPattern(names)
		changedPattern := retainedNamesPattern(changedNames)
		contractUsers := map[string]bool{}
		valueEditsOnly := len(constPairs) != 0 && len(addedConsts)+len(removedConsts)+len(addedTypes)+len(removedStructs) == 0
		for j, d := range newDecls {
			if edited[d] {
				continue
			}
			if fn, ok := d.(*ast.FuncDecl); ok {
				if addedFunctions[d] && (len(changedNames) == 0 || !changedPattern.MatchString(retainedNormalized(retainedHeader(fn)))) {
					continue
				}
				if pat.MatchString(retainedNormalized(retainedHeader(fn))) {
					if !valueEditsOnly || !retainedConstValueContractOnly(fn, pat) {
						return retainedValueDependencyPlan{}, fmt.Errorf("the signature of %s names an added or edited const or struct", fn.Name)
					}
					contractUsers[fn.Name] = true
				}
			} else if _, ns := d.(*ast.NamespaceDecl); !ns && pat.MatchString(newSpans[j]) &&
				(!editedStructs[d] || len(changedNames) != 0 && changedPattern.MatchString(newSpans[j])) {
				return retainedValueDependencyPlan{}, fmt.Errorf("declaration at %s names an added or edited const or struct", retainedLineKey(d.Pos()))
			}
		}
		// A changed contract value can retract a caller's proof even though the
		// function's syntax did not change. Recheck the whole caller closure.
		// Reuse captured name facts only for byte-identical function spans;
		// edited/new functions are scanned from their current syntax.
		unchangedUses := map[*ast.FuncDecl]retainedBodyUses{}
		if len(names) != 0 {
			for live, current := range pairedNew {
				if uses, ok := r.bodyUses[live]; ok {
					oldSpan, newSpan := spanOf(live)
					if oldSpan != "" && oldSpan == newSpan {
						unchangedUses[current] = uses
					}
				}
			}
		}
		mentionsCurrent := func(fn *ast.FuncDecl, selected map[string]bool) bool {
			if uses, ok := unchangedUses[fn]; ok {
				for _, name := range uses.names {
					if selected[name] {
						return true
					}
				}
				return false
			}
			return retainedMentionsAny(fn, selected)
		}
		for grew := len(contractUsers) != 0; grew; {
			grew = false
			for _, d := range newDecls {
				fn, ok := d.(*ast.FuncDecl)
				if ok && !contractUsers[fn.Name] && mentionsCurrent(fn, contractUsers) {
					contractUsers[fn.Name] = true
					grew = true
				}
			}
		}
		liveConsts := map[string]*ast.ConstDecl{}
		liveValues := map[string]ast.Decl{} // consts, globals and externs
		for _, sd := range r.decls {
			switch n := sd.Decl.(type) {
			case *ast.ConstDecl:
				liveConsts[retainedLineKey(n.Pos())+"|"+n.Name] = n
				liveValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			case *ast.ExternFuncDecl:
				liveValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			case *ast.GlobalDecl:
				liveValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			}
		}
		scratchConsts := map[string]*ast.ConstDecl{}
		scratchValues := map[string]ast.Decl{} // consts, globals and externs
		scratchTypes := map[string]ast.Decl{}  // structs and enums
		for _, d := range retainedWalkDecls(scratch) {
			switch n := d.(type) {
			case *ast.ExternFuncDecl:
				scratchValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			case *ast.GlobalDecl:
				scratchValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			case *ast.ConstDecl:
				scratchConsts[retainedLineKey(n.Pos())+"|"+n.Name] = n
				scratchValues[retainedLineKey(n.Pos())+"|"+n.Name] = n
			case *ast.StructDecl, *ast.EnumDecl, *ast.ConstEnumDecl:
				scratchTypes[retainedLineKey(n.Pos())+"|"+retainedTypeDeclName(n)] = n
			}
		}
		removedTargets := map[Type]bool{}
		if len(removedStructs) != 0 {
			liveStructs := map[string]scopedDecl{}
			for _, sd := range r.decls {
				if st, ok := sd.Decl.(*ast.StructDecl); ok {
					liveStructs[retainedLineKey(st.Pos())+"|"+st.Name] = sd
				}
			}
			for _, ost := range removedStructs {
				sd, ok := liveStructs[retainedLineKey(ost.Pos())+"|"+ost.Name]
				st, _ := a.namedTypes[joinQualifiedName(sd.Namespace, ost.Name)].(*StructType)
				if !ok || st == nil || st.Builtin || len(st.TypeParams) != 0 {
					return retainedValueDependencyPlan{}, fmt.Errorf("removed struct %s not found in the analysis", ost.Name)
				}
				line := sd.Decl.Pos()
				for _, d := range a.diagnostics {
					if d.Pos.File == line.File && d.Pos.Line == line.Line {
						return retainedValueDependencyPlan{}, fmt.Errorf("removed struct %s has diagnostics", ost.Name)
					}
				}
				removedTargets[st] = true
				removedStructLive = append(removedStructLive, sd)
			}
		}
		for _, sd := range addedTypes {
			prepared := scratchTypes[retainedLineKey(sd.Pos())+"|"+retainedTypeDeclName(sd)]
			if prepared == nil {
				return retainedValueDependencyPlan{}, fmt.Errorf("prepared form of added type %s not found", retainedTypeDeclName(sd))
			}
			addedTypePrepared = append(addedTypePrepared, prepared)
		}
		for _, e := range constPairs {
			live := liveConsts[retainedLineKey(e[0].Pos())+"|"+e[0].Name]
			prepared := scratchConsts[retainedLineKey(e[1].Pos())+"|"+e[1].Name]
			if live == nil || prepared == nil {
				return retainedValueDependencyPlan{}, fmt.Errorf("const %s not found in the analysis", e[0].Name)
			}
			line := live.Pos()
			for _, d := range a.diagnostics {
				if d.Pos.File == line.File && d.Pos.Line == line.Line {
					return retainedValueDependencyPlan{}, fmt.Errorf("const %s has diagnostics", e[0].Name)
				}
			}
			constLive = append(constLive, [2]*ast.ConstDecl{live, prepared})
		}
		for _, cd := range removedConsts {
			name := retainedValueDeclName(cd)
			live := liveValues[retainedLineKey(cd.Pos())+"|"+name]
			if live == nil {
				return retainedValueDependencyPlan{}, fmt.Errorf("removed %s not found in the analysis", name)
			}
			line := live.Pos()
			for _, d := range a.diagnostics {
				if d.Pos.File == line.File && d.Pos.Line == line.Line {
					return retainedValueDependencyPlan{}, fmt.Errorf("removed %s has diagnostics", name)
				}
			}
			removedConstLive = append(removedConstLive, live)
		}
		if err := r.removableExterns(removedConstLive); err != nil {
			return retainedValueDependencyPlan{}, err
		}
		for _, d := range addedConsts {
			prepared := scratchValues[retainedLineKey(d.Pos())+"|"+retainedValueDeclName(d)]
			if prepared == nil {
				return retainedValueDependencyPlan{}, fmt.Errorf("prepared form of added %s not found", retainedValueDeclName(d))
			}
			addedConstPrepared = append(addedConstPrepared, prepared)
		}
		spliced := map[*ast.FuncDecl]bool{}
		for _, sp := range splices {
			spliced[sp.live] = true
		}
		for _, fn := range removedLive {
			spliced[fn] = true // removed, or declared again and analyzed with the added functions
		}
		// A struct is named by type expressions and literals, which the identifier scan
		// does not see, so the edited function's text is matched too.
		spanOf := map[ast.Decl]string{}
		if len(addedTypes)+len(removedStructs) != 0 {
			for j, d := range newDecls {
				spanOf[d] = newSpans[j]
			}
		}
		for _, sd := range r.decls {
			fn, ok := sd.Decl.(*ast.FuncDecl)
			if !ok || spliced[fn] {
				continue
			}
			current := pairedNew[fn]
			if current == nil {
				current = fn
			}
			if !contractUsers[fn.Name] && !mentionsCurrent(current, names) && (len(addedTypes)+len(removedStructs) == 0 || !retainedNameTextMatch(spanOf[pairedNew[fn]], names, pat)) &&
				(len(removedTargets) == 0 || !a.retainedUsesTypes(fn, removedTargets, names, map[Type]bool{})) {
				continue
			}
			nfn := pairedNew[fn]
			if nfn == nil || !retainedPlainFunction(fn) {
				return retainedValueDependencyPlan{}, fmt.Errorf("%s uses an added or edited name but cannot be re-analyzed alone", fn.Name)
			}
			splices = append(splices, retainedSplice{fn, nfn})
			newTexts[nfn] = retainedText(nfn)
			spliced[fn] = true
		}
		r.LastStats.ConstUsers = len(splices)
	}
	return retainedValueDependencyPlan{constLive, addedConstPrepared, removedConstLive, addedTypePrepared, removedStructLive, splices}, nil
}
