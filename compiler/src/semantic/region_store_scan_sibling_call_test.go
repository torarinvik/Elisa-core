package semantic

import (
	"testing"

	"elisacore/src/ast"
)

// A store scan can read a callee's body before the analyzer has resolved it (a declaration not
// analyzed yet, or a parallel worker's pristine copy). There a call to a sibling of the callee's
// own module still has its bare spelling: `statement`, not `Writing.statement`. The scan must
// resolve it in the callee's module, as the analyzer will, and not in the module of the
// function whose call it checks, so that the verdict does not depend on which body the analyzer
// reached first. Resolved from `Source`, the call names nothing, and the scan assumes a header
// store of `head` into `writer` that `Writing.statement` never makes. `Other.statement` shares
// the bare name, so the store-flow summary cannot pick the callee by its last segment either.
const storeScanSiblingCallSource = `module Other:
    public:
        def statement(count: i64) -> i64:
            count + 1

module Writing:
    public:
        struct Writer:
            problems: mutable darray[u8]

        def statements(text: mutable darray[u8]&, writer: mutable Writer&, body: darray[i64]&) -> void can[Abort.Panic, Memory.Allocate]:
            for position in 0..<body.count |text, writer, body|:
                statement(text, writer, body[position])

    private:
        def statement(text: mutable darray[u8]&, writer: mutable Writer&, value: i64) -> void can[Abort.Panic, Memory.Allocate]:
            text.push(65)
            writer.problems.push(66)

module Source:
    public:
        def function(writer: mutable Writing::Writer&, body: darray[i64]&) -> void can[Abort.Panic, Memory.Allocate]:
            head: mutable darray[u8] = []
            Writing::statements(&head, writer, body)
            writer.problems.push(head[0]) if head.count > 0
`

func TestStoreScanResolvesBareSiblingCallInCalleeModule(t *testing.T) {
	for _, resolved := range []bool{true, false} {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_sibling_call.elisa", storeScanSiblingCallSource, AnalyzeOptions{})
		for _, diagnostic := range result.Diagnostics {
			if diagnostic.Severity == DiagnosticSeverityError {
				t.Fatalf("the program stores nothing of head into writer: %s", diagnostic.Message)
			}
		}
		a := result.analyzer
		statements := storeScanFindQualifiedFunc(t, a, "Writing.statements")
		if !resolved {
			storeScanRespellBareCallee(t, statements, "Writing.statement", "statement")
		}
		// Scan as the check of Source.function does: from its module, with no cached verdicts.
		a.currentScope = a.globalScope
		a.currentNamespace = "Source"
		a.storeScanCache = nil
		a.storeFlowSummaries = nil
		if got := a.calleeStoreModeInto(statements, 0, 1); got != storeNone {
			t.Fatalf("resolved body %v: statements stores text into writer with mode %d, want none", resolved, got)
		}
		if a.currentNamespace != "Source" {
			t.Fatalf("the scan left the namespace at %q, want the caller's Source", a.currentNamespace)
		}
	}
}

// storeScanFindQualifiedFunc finds a module member by its qualified symbol name.
func storeScanFindQualifiedFunc(t *testing.T, a *Analyzer, name string) *ast.FuncDecl {
	t.Helper()
	for decl, symbol := range a.funcDeclSymbols {
		if symbol != nil && symbol.Name == name {
			return decl
		}
	}
	t.Fatalf("function %s not found", name)
	return nil
}

// storeScanRespellBareCallee gives the call to qualified in decl's body the bare spelling it
// has before the analyzer resolves the body.
func storeScanRespellBareCallee(t *testing.T, decl *ast.FuncDecl, qualified, bare string) {
	t.Helper()
	respelled := 0
	walkStoreScanNodes(decl.Body, func(node any) {
		if call, isCall := node.(*ast.CallExpr); isCall && call != nil {
			if ident, isIdent := call.Func.(*ast.Ident); isIdent && ident != nil && ident.Name == qualified {
				call.Func = &ast.Ident{Position: ident.Position, Name: bare}
				respelled++
			}
		}
	})
	if respelled == 0 {
		t.Fatalf("no call to %s in %s", qualified, decl.Name)
	}
}
