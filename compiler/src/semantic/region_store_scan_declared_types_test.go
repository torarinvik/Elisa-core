package semantic

import (
	"reflect"
	"strings"
	"testing"

	"elisacore/src/ast"
)

// A parallel body worker may scan `fill` before or after it has analysed fill's body. The
// verdict for storing `source` into `report` must not depend on which: the pushed struct
// literal holds only scalars, typed from the declared `Row` and from the parameter's declared
// fields, so nothing of `source` reaches `report` either way.
const storeScanDeclaredTypesSource = `module Demo:
    struct Source:
        names: darray[sview]
        lines: darray[u32]
        offsets: darray[u32]

    struct Row:
        line: u32
        offset: u32
        first: usize

    struct Report:
        rows: mutable darray[Row]

    def fill(source: Source&, report: mutable Report&) -> void can[Abort.Panic, Memory.Allocate]:
        for row in 0..<source.names.count |source, report|:
            continue if row >= source.lines.count or row >= source.offsets.count
            report.rows.push(Row{line: source.lines[row], offset: source.offsets[row] - 1, first: report.rows.count})
`

func TestStoreScanVerdictIgnoresWhetherTheCalleeBodyIsAnalysed(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_declared_types.elisa", storeScanDeclaredTypesSource, AnalyzeOptions{})
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Severity == DiagnosticSeverityError {
			t.Fatalf("unexpected error: %s", diagnostic.Message)
		}
	}
	a := result.analyzer
	fill := storeScanFindQualifiedFunc(t, a, "Demo.fill")
	a.currentScope = a.globalScope
	a.currentNamespace = "Demo"
	verdict := func() storeMode {
		resetStoreScanMemos(a)
		// The body scan itself: the store-flow summary in front of it may settle this call
		// early, but not every call, and the scan's own verdict must be order-free too.
		return a.calleeStoreModeIntoBody(fill, 0, 1, map[storeScanKey]bool{})
	}
	analysed := verdict()
	// The state of a worker that has not reached fill's body: no expression types at all.
	a.exprTypes = map[ast.Expr]Type{}
	a.exprTypeOverlay = nil
	unanalysed := verdict()
	if analysed != unanalysed {
		t.Fatalf("the verdict depends on whether fill was analysed: %d with its types, %d without", analysed, unanalysed)
	}
	if analysed != storeNone {
		t.Fatalf("fill stores source into report with mode %d, want none", analysed)
	}
}

// resetStoreScanMemos drops every memo the store scan and its store-flow summary keep, so the
// next scan recomputes from the analyzer's current state.
func resetStoreScanMemos(a *Analyzer) {
	resetStoreScanMemoFields(reflect.ValueOf(a).Elem())
}

// resetStoreScanMemoFields clears the memo maps of one struct and of the structs it embeds.
func resetStoreScanMemoFields(value reflect.Value) {
	for index := 0; index < value.NumField(); index++ {
		field := value.Type().Field(index)
		switch {
		case field.Anonymous && field.Type.Kind() == reflect.Struct:
			resetStoreScanMemoFields(value.Field(index))
		case field.Type.Kind() == reflect.Map && (strings.HasPrefix(field.Name, "storeScan") || field.Name == "storeFlowSummaries"):
			settable(value.Field(index)).Set(reflect.Zero(field.Type))
		}
	}
}
