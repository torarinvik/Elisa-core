package semantic

import (
	"strings"
	"testing"
)

// A struct's fields and a function's body may be spliced in from an included
// file. Editing only that file must not reuse the old declaration.
func TestRetainedAnalysisRereadsTextIncludedInsideADeclaration(t *testing.T) {
	cases := []struct{ name, before, after string }{
		{
			name: "struct fields",
			before: "#line 1 main.elisa\nstruct Table:\n#line 1 fields.elisa\n    first: i64 = 0\n#line 3 main.elisa\n\n" +
				"def read(table: Table) -> i64:\n    table.first\n",
			after: "#line 1 main.elisa\nstruct Table:\n#line 1 fields.elisa\n    first: i64 = 0\n    second: i64 = 0\n#line 3 main.elisa\n\n" +
				"def read(table: Table) -> i64:\n    table.first + table.second\n",
		},
		{
			name: "function body",
			before: "#line 1 main.elisa\ndef value() -> bool:\n#line 1 body.elisa\n    return true\n#line 3 main.elisa\n\n" +
				"def other() -> i64:\n    1\n",
			after: "#line 1 main.elisa\ndef value() -> bool:\n#line 1 body.elisa\n    return 1\n#line 3 main.elisa\n\n" +
				"def other() -> i64:\n    1\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			options := AnalyzeOptions{}
			_, retained := AnalyzeRetained(retainedParse(t, c.before), retainedParse(t, c.before), []byte(c.before), options)
			updated, err := retained.Update(retainedParse(t, c.after), retainedParse(t, c.after), []byte(c.after))
			if err == nil {
				t.Fatalf("update reused the declaration around the edited include: %+v\n%s", retained.LastStats, retainedDiagnostics(updated))
			}
			if !strings.Contains(err.Error(), "text included inside the declaration") {
				t.Fatalf("update declined for another reason: %v", err)
			}
		})
	}
}

// A comment or a `"""` block at the top of an included file is not code, so the
// declaration before the include keeps its retained analysis.
func TestRetainedAnalysisKeepsDeclarationWhenIncludedHeaderCommentChanges(t *testing.T) {
	options := AnalyzeOptions{}
	before := "#line 1 a.elisa\ndef first(x: i64) -> i64:\n    return x\n\n" +
		"#line 1 b.elisa\n\"\"\"\nb's header\n\"\"\"\n# more\n\ndef second(y: i64) -> i64:\n    return first(y)\n"
	edited := strings.Replace(before, "b's header\n", "b's header, edited\n", 1)
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), options)
	updated, err := retained.Update(retainedParse(t, edited), retainedParse(t, edited), []byte(edited))
	if err != nil {
		t.Fatalf("an edited header comment fell back: %v", err)
	}
	fresh := AnalyzeWithOptions(retainedParse(t, edited), options)
	if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
		t.Fatalf("diverged\n got:\n%s\nwant:\n%s", got, want)
	}
}
