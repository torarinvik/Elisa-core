package semantic

import (
	"os/exec"
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/smt"
)

func TestSMTImmutableSviewSuffixIndex(t *testing.T) {
	for _, result := range []string{"suffix", "suffix + 1"} {
		source := "def has_suffix(text: sview, suffix: u8) -> bool:\n    ensure result == (text.len > 0 and text[text.len - 1] == suffix)\n    return text.len > 0 and text[text.len - 1] == " + result + "\n"
		r := analyzeContractStrict(t, "sview_suffix.elisa", source)
		rejected := strings.Contains(allDiagnostics(r), "could not be proven")
		if (result == "suffix" && len(r.Errors()) != 0) || rejected != (result != "suffix") {
			t.Fatalf("result %s: %s", result, allDiagnostics(r))
		}
	}
}

func TestSMTSviewIndexWPSubstitutesImmutableLocalIndex(t *testing.T) {
	for _, tc := range []struct {
		name, returned string
		wantError      bool
	}{
		{"matching", "text[local] > 0", false},
		{"wrong-index", "text[other] > 0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			extra := ""
			if tc.name == "wrong-index" {
				extra = ", other: usize"
			}
			source := "def positive(text: sview, index: usize" + extra + ") -> bool:\n    requires index < text.len\n    requires text[index] > 0\n    ensure result\n    local: usize = index\n    return " + tc.returned + "\n"
			result := analyzeContractStrict(t, "sview_index_wp.elisa", source)
			if (len(result.Errors()) != 0) != tc.wantError {
				t.Fatalf("want error=%v, got:\n%s", tc.wantError, allDiagnostics(result))
			}
		})
	}
}

func TestSMTSviewIndexDeclinesMutableAndLocalBindings(t *testing.T) {
	sources := []string{
		// The return differs syntactically from the clause (`>= 1`): an identical return holds by
		// reflexivity at the return point (both read the current binding), which is sound and is
		// not what this test is about. The SMT sview model itself must decline the mutable binding.
		"def f(text: mutable sview) -> bool:\n    ensure result == (text.len > 0 and text[0] == 65)\n    return text.len >= 1 and text[0] == 65\n",
		"def f(text: sview) -> bool:\n    ensure result == (text.len > 0 and text[0] == 65)\n    local: sview = text\n    return local.len > 0 and local[0] == 65\n",
	}
	for _, source := range sources {
		r := analyzeContractStrict(t, "unstable_sview.elisa", source)
		if !strings.Contains(allDiagnostics(r), "could not be proven") {
			t.Fatalf("unstable binding accepted: %s", allDiagnostics(r))
		}
	}
}

func TestSMTSviewIndexDoesNotReusePreMutationSnapshot(t *testing.T) {
	source := `def wrong(text: sview, storage: mutable darray[u8]&) -> bool:
    requires storage.count > 0
    ensure result == (text.len > 0 and text[0] == 65)
    before: bool = text.len > 0 and text[0] == 65
    storage[0] <- 66
    return before
`
	r := analyzeContractStrict(t, "sview_alias_mutation.elisa", source)
	if !strings.Contains(allDiagnostics(r), "could not be proven") {
		t.Fatalf("old byte snapshot accepted: %s", allDiagnostics(r))
	}
}

func TestSMTSviewIndexRejectsSubstitutionShadowingAndCalls(t *testing.T) {
	for _, name := range []string{"plain", "substitution", "string_substitution", "shadow", "callee", "call", "overloaded"} {
		t.Run(name, func(t *testing.T) {
			id := &ast.Ident{Name: "text"}
			function := &ast.FuncDecl{Params: []ast.ParamDecl{{Name: "text"}}, Body: []ast.Stmt{&ast.ReturnStmt{Value: &ast.BoolLit{Value: true}}}}
			analyzer := &Analyzer{currentFuncDecl: function, currentScope: NewScope(nil)}
			analyzer.currentScope.Define(&Symbol{Name: "text", Kind: SymbolParam, Type: &SViewType{}, Node: function, ParamIndex: 0})
			translator := &smtTranslator{a: analyzer}
			var env map[string]string
			switch name {
			case "substitution":
				env = map[string]string{"text": "other"}
			case "string_substitution":
				env = map[string]string{"\x00string:text": "other"}
			case "shadow":
				analyzer.currentScope = NewScope(analyzer.currentScope)
				analyzer.currentScope.Define(&Symbol{Name: "text", Kind: SymbolLocal, Type: &SViewType{}})
			case "callee":
				translator.calleeBodyDepth = 1
			case "call":
				function.Body = []ast.Stmt{&ast.ReturnStmt{Value: &ast.CallExpr{}}}
			case "overloaded":
				function.Body = []ast.Stmt{&ast.ReturnStmt{Value: &ast.BinaryExpr{Op: lexer.TOKEN_EQEQ, Left: &ast.IntLit{Value: "1"}, Right: &ast.IntLit{Value: "1"}, LoweredCall: &ast.CallExpr{}}}}
			}
			if got := translator.immutableSviewArrayParameter(id, env); got != (name == "plain") {
				t.Fatalf("accepted=%v", got)
			}
		})
	}
}

func TestSMTClampedSliceLengthMatchesExpandedTerm(t *testing.T) {
	if _, err := exec.LookPath(smt.ResolveBinary("")); err != nil {
		t.Skip("solver unavailable")
	}
	solver, err := smt.Open(smt.Options{PerQueryTimeoutMillis: 2000})
	if err != nil {
		t.Fatal(err)
	}
	defer solver.Close()

	// Use the compact term's own binder names as free names in the inputs.
	// A change to the binding order can capture them and change the result.
	n, start, end := "(+ n s)", "(- s e)", "(+ e n)"
	lo0 := "(ite (> " + start + " 0) " + start + " 0)"
	lo := "(ite (> " + lo0 + " " + n + ") " + n + " " + lo0 + ")"
	hi0 := "(ite (>= " + end + " 0) " + end + " " + n + ")"
	hi1 := "(ite (> " + hi0 + " " + n + ") " + n + " " + hi0 + ")"
	hi := "(ite (< " + hi1 + " " + lo + ") " + lo + " " + hi1 + ")"
	expanded := "(ite (<= " + n + " 0) 0 (- " + hi + " " + lo + "))"
	query := "(declare-const n Int)\n(declare-const s Int)\n(declare-const e Int)\n" +
		"(assert (not (= " + expanded + " " + smtClampedSliceLength(n, start, end) + ")))"
	if verdict, _ := solver.Check(query); verdict != smt.Unsat {
		t.Fatalf("slice length terms differ or could not be compared: %v", verdict)
	}
}

func TestSMTClampedSliceStartMatchesExpandedTerm(t *testing.T) {
	if _, err := exec.LookPath(smt.ResolveBinary("")); err != nil {
		t.Skip("solver unavailable")
	}
	solver, err := smt.Open(smt.Options{PerQueryTimeoutMillis: 2000})
	if err != nil {
		t.Fatal(err)
	}
	defer solver.Close()

	// The inputs reuse the compact term's binder names, as above.
	n, start := "(+ n s)", "(- s lo0)"
	lo0 := "(ite (> " + start + " 0) " + start + " 0)"
	expanded := "(ite (> " + lo0 + " " + n + ") " + n + " " + lo0 + ")"
	query := "(declare-const n Int)\n(declare-const s Int)\n(declare-const lo0 Int)\n" +
		"(assert (not (= " + expanded + " " + smtClampedSliceStart(n, start) + ")))"
	if verdict, _ := solver.Check(query); verdict != smt.Unsat {
		t.Fatalf("slice start terms differ or could not be compared: %v", verdict)
	}
}
