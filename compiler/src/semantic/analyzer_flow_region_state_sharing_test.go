//go:build cgo

package semantic

import (
	"reflect"
	"testing"

	"elisacore/src/ast"
)

// sharedFieldLevels nests LEVELS tables, each of which two fields share, over a dependency on
// the first parameter: 2^LEVELS paths through LEVELS tables.
func sharedFieldLevels(levels int) regionRefState {
	state := regionRefStateFromParamDependency(0)
	for range levels {
		state = withPackedStoreProvenanceSummary(regionRefState{ParamOnlySummary: true, Fields: map[string]regionRefState{"left": state, "right": state}})
	}
	return state
}

func instantiateForTest(state, argument regionRefState) (regionRefState, bool) {
	a := &Analyzer{}
	return a.instantiateReturnProvenanceWithContext(state, []ast.Expr{&ast.Ident{Name: "argument"}}, &instantiateReturnProvenanceContext{
		seen:      map[uintptr]struct{}{},
		argStates: map[int]instantiateReturnProvenanceArgResult{0: {state: argument, ok: true, computed: true}},
		fields:    map[uintptr]map[string]regionRefState{},
	})
}

func TestASummaryIsInstantiatedOnceForEachSharedTable(t *testing.T) {
	argument := regionRefStateFromParamDependency(3)
	// Visiting every path of this one would never end.
	deep, ok := instantiateForTest(sharedFieldLevels(200), argument)
	if !ok {
		t.Fatal("the summary lost its provenance")
	}
	for level := range 200 {
		left, right := deep.Fields["left"], deep.Fields["right"]
		if level < 199 && regionRefFieldsIdentity(left.Fields) != regionRefFieldsIdentity(right.Fields) {
			t.Fatalf("level %d: two fields that shared a table do not any more", level)
		}
		deep = left
	}
	if index, ok := singleRegionParamDepIndex(deep); !ok || index != 3 {
		t.Fatalf("the innermost field does not depend on the argument: %+v", deep)
	}
}

func TestSharingATableDoesNotChangeASummary(t *testing.T) {
	apart := func(state regionRefState) regionRefState { return state }
	apart = func(state regionRefState) regionRefState {
		if len(state.Fields) == 0 {
			return state
		}
		fields := map[string]regionRefState{}
		for name, field := range state.Fields {
			fields[name] = apart(field)
		}
		state.Fields = fields
		return state
	}
	argument := sharedFieldLevels(2)
	shared, sharedOK := instantiateForTest(sharedFieldLevels(6), argument)
	separate, separateOK := instantiateForTest(apart(sharedFieldLevels(6)), argument)
	if sharedOK != separateOK || !reflect.DeepEqual(shared, separate) {
		t.Fatal("a summary with shared tables is instantiated differently from one without")
	}
}
