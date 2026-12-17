package semantic

import (
	"testing"

	"elisacore/src/ast"
)

func TestSpecializationYieldedFactsArePrivateOnDemand(t *testing.T) {
	first, second, absent := &ast.IntLit{Value: "1"}, &ast.IntLit{Value: "2"}, &ast.IntLit{Value: "3"}
	facts := yieldedFacts{
		region:    regionRefState{Fields: map[string]regionRefState{"item": {DirectParamDep: 1}}},
		hasRegion: true,
		view:      storageViewDependencyState{Sources: make([]string, 1, 4)},
		hasView:   true,
	}
	root := &Analyzer{}
	root.yieldedValueFacts = map[ast.Expr]yieldedFacts{first: facts, second: facts}
	worker := cloneAnalyzerValueForSpecialization(root).Addr().Interface().(*Analyzer)
	if len(worker.yieldedValueFacts) != 0 {
		t.Fatal("eagerly copied yielded facts")
	}
	if _, ok := worker.lookupYieldedFacts(absent); ok {
		t.Fatal("invented missing facts")
	}
	row, ok := worker.lookupYieldedFacts(first)
	if !ok || !row.hasRegion || len(worker.yieldedValueFacts) != 1 || cap(row.view.Sources) != 1 {
		t.Fatal("expected one isolated row")
	}
	delete(row.region.Fields, "item")
	if _, ok := root.yieldedValueFacts[first].region.Fields["item"]; !ok {
		t.Fatal("changed canonical fields")
	}
	if again, _ := worker.lookupYieldedFacts(first); len(again.region.Fields) != 0 {
		t.Fatal("lost private change")
	}
	worker.yieldedValueFacts[second] = yieldedFacts{}
	if _, ok := worker.yieldedRegionState(second); ok {
		t.Fatal("empty private facts must shadow canonical facts")
	}
}
