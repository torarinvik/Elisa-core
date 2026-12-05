package semantic

import (
	"testing"

	"elisacore/src/ast"
)

// An effect a callee's body added after the caller's body was analyzed must reach the caller's
// recorded facts once the permission rows are settled.
func TestRefreshFunctionAnalysisPermissionFactsUsesSettledRows(t *testing.T) {
	stale := &FuncType{PermissionRefs: []ast.PermissionRef{{Name: "Abort", Member: "Panic"}}}
	transforms := dedupeAndSortFactTransforms(factTransformsFromPermissions(stale))
	analysis := &FunctionAnalysis{FactTransforms: transforms}
	settled := &FuncType{PermissionRefs: []ast.PermissionRef{{Name: "Abort", Member: "Panic"}, {Name: "Unsafe", Member: "RawExtern"}}}
	refreshFunctionAnalysisPermissionFacts(analysis, settled)
	got := analysis.FactSnapshot.RequiredEffects
	if len(got) != 2 || got[0] != "Abort.Panic" || got[1] != "Unsafe.RawExtern" {
		t.Fatalf("required effects after refresh = %v", got)
	}
}
