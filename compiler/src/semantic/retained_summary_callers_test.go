package semantic

import (
	"strings"
	"testing"

	"elisacore/src/ast"
)

// Two modules declare a call cycle under the same function names. An edit that changes
// the summary of one module's cycle re-analyzes that cycle and its callers; the other
// module's cycle shares only the names and keeps its analysis.
const retainedSameNamedLeftCycle = `
module Left:
    def pack(value: i64&) -> BorrowedBox:
        return BorrowedBox{value: value}
    def walk(value: i64&, count: i64) -> BorrowedBox:
        if count <= 0:
            return pack(value)
        return step(value, count - 1)
    def step(value: i64&, count: i64) -> BorrowedBox:
        return walk(value, count)
`
const retainedSameNamedRightCycle = `
module Right:
    def walk(value: i64&, count: i64) -> BorrowedBox:
        if count <= 0:
            return BorrowedBox{value: &root}
        return step(value, count - 1)
    def step(value: i64&, count: i64) -> BorrowedBox:
        return walk(value, count)
`

// retainedSameNamedCycleCase spells the callers of the two cycles one way.
type retainedSameNamedCycleCase struct {
	source  string
	escapes string // the caller of Left's cycle, by qualified name
	keeps   string // the caller of Right's cycle
}

var retainedSameNamedCycleCases = map[string]retainedSameNamedCycleCase{
	"qualified callers": {
		source: retainedBorrowSummaryPrefix + retainedSameNamedLeftCycle + retainedSameNamedRightCycle + `
def escapes() -> BorrowedBox:
    local: i64 = 1
    return Left::walk(&local, 2)
def keeps() -> BorrowedBox:
    local: i64 = 1
    return Right::walk(&local, 2)
`,
		escapes: "escapes", keeps: "keeps",
	},
	"sibling callers": {
		source: retainedBorrowSummaryPrefix + retainedSameNamedLeftCycle + `    def escapes() -> BorrowedBox:
        local: i64 = 1
        return walk(&local, 2)
` + retainedSameNamedRightCycle + `    def keeps() -> BorrowedBox:
        local: i64 = 1
        return walk(&local, 2)
`,
		escapes: "Left.escapes", keeps: "Right.keeps",
	},
}

// retainedFunctionsByQualifiedName maps each declared function of the retained analysis
// to the qualified name of its function type.
func retainedFunctionsByQualifiedName(t *testing.T, state *RetainedAnalysis) map[string]*ast.FuncDecl {
	t.Helper()
	functions := map[string]*ast.FuncDecl{}
	for _, decl := range retainedWalkDecls(state.a.file) {
		fn, isFunction := decl.(*ast.FuncDecl)
		if !isFunction {
			continue
		}
		symbol := state.a.funcDeclSymbols[fn]
		if symbol == nil {
			t.Fatalf("function %q has no symbol", fn.Name)
		}
		functions[symbol.Type.(*FuncType).Name] = fn
	}
	return functions
}

func TestRetainedSummaryCycleLeavesSameNamedCycleOfAnotherModule(t *testing.T) {
	for name, example := range retainedSameNamedCycleCases {
		t.Run(name, func(t *testing.T) {
			withOneAndTwoWorkers(t, func(t *testing.T) { checkRetainedSameNamedCycles(t, example) })
		})
	}
}

func checkRetainedSameNamedCycles(t *testing.T, example retainedSameNamedCycleCase) {
	t.Helper()
	source := example.source
	changed := strings.Replace(source, "BorrowedBox{value: value}", "BorrowedBox{value: &root}", 1)
	if len(source) != len(changed) || source == changed {
		t.Fatal("invalid same-width edit")
	}
	reanalyzed := []string{"Left.walk", "Left.step", example.escapes}
	kept := []string{"Right.walk", "Right.step", example.keeps}
	_, state := AnalyzeRetained(retainedParse(t, source), retainedParse(t, source), []byte(source), AnalyzeOptions{})
	for step, current := range []string{changed, source, changed} {
		data, err := state.MarshalState()
		if err != nil {
			t.Fatal(err)
		}
		state, err = RestoreAnalysisState(data)
		if err != nil {
			t.Fatal(err)
		}
		functions := retainedFunctionsByQualifiedName(t, state)
		before := map[string]any{}
		for _, name := range append(append([]string{"Left.pack"}, reanalyzed...), kept...) {
			if functions[name] == nil {
				t.Fatalf("function %q is not declared; have %d functions", name, len(functions))
			}
			before[name] = state.a.functionAnalyses[functions[name]].CFG
		}
		warm, err := state.Update(retainedParse(t, current), retainedParse(t, current), []byte(current))
		if err != nil {
			t.Fatal(err)
		}
		cold := AnalyzeWithOptions(retainedParse(t, current), AnalyzeOptions{})
		wantEscape := current == source
		for label, result := range map[string]*Result{"cold": cold, "retained": warm} {
			if strings.Contains(retainedDiagnostics(result), "function-local storage") != wantEscape {
				t.Fatalf("%s escape outcome wrong at revision %d: %s", label, step, retainedDiagnostics(result))
			}
		}
		for _, name := range reanalyzed {
			if any(state.a.functionAnalyses[functions[name]].CFG) == before[name] {
				t.Fatalf("revision %d kept the analysis of %s, which reads the changed summary", step, name)
			}
		}
		for _, name := range kept {
			if any(state.a.functionAnalyses[functions[name]].CFG) != before[name] {
				t.Fatalf("revision %d re-analyzed %s, which only shares a name with the changed cycle", step, name)
			}
		}
		assertRetainedLiveResultParity(t, cold, warm)
	}
}
