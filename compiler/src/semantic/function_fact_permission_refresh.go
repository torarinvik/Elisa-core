package semantic

import "elisacore/src/ast"

// refreshFunctionPermissionFacts rebuilds the effect facts of every analyzed function from its
// settled permission rows.
//
// A body's analysis records its "requires effect authority" facts from the function's permission
// rows as they stand when that body finishes. Those rows include what each callee's body has
// added so far, so a caller analyzed before its callee recorded fewer effects than one analyzed
// after it: with parallel body workers the facts changed from run to run. The permission phase
// after the bodies solves the rows to a whole-program fixpoint; replacing the recorded effect
// facts with that solution makes them independent of the order the bodies ran in.
func (a *Analyzer) refreshFunctionPermissionFacts(decls []scopedDecl) {
	for _, scoped := range permissionFunctionDecls(decls) {
		fn, isFunction := scoped.Decl.(*ast.FuncDecl)
		if !isFunction {
			continue
		}
		analysis := a.functionAnalyses[fn]
		if analysis == nil {
			continue
		}
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			symbol, found := a.symbolForFuncDecl(fn)
			if !found {
				return
			}
			if fnType, isFuncType := symbol.Type.(*FuncType); isFuncType && fnType != nil {
				refreshFunctionAnalysisPermissionFacts(analysis, fnType)
			}
		})
	}
}

// refreshFunctionAnalysisPermissionFacts swaps the signature-permission transforms of one
// analysis for those of fnType's current rows and rebuilds the summaries derived from them.
func refreshFunctionAnalysisPermissionFacts(analysis *FunctionAnalysis, fnType *FuncType) {
	transforms := make([]FactTransform, 0, len(analysis.FactTransforms))
	for _, transform := range analysis.FactTransforms {
		if transform.SourceKind != FactSourcePermission {
			transforms = append(transforms, transform)
		}
	}
	transforms = append(transforms, factTransformsFromPermissions(fnType)...)
	transforms = dedupeAndSortFactTransforms(transforms)
	analysis.FactTransforms = transforms
	analysis.FactSnapshot = buildFunctionFactSnapshot(fnType, analysis.CFG, transforms, analysis.AliasSets)
	analysis.FactExitSummary = buildFunctionFactExitSummary(transforms)
	analysis.EffectSummary = buildFunctionFactEffectSummary(transforms)
}
