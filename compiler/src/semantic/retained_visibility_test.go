package semantic

import (
	"strings"
	"testing"
)

// A section line or a word before a declaration decides who may name it. Neither moves a line
// or touches the keyword, and an update must not take the declaration as unchanged.
func TestAnUpdateSeesWhoMayNameADeclaration(t *testing.T) {
	declarations := map[string]string{
		"def hidden(x: i64) -> i64:\n            x + 1\n":                       "M::hidden(1)",
		"const hidden: i64 = 3\n":                                               "M::hidden",
		"global hidden: i64 = 3\n":                                              "M::hidden",
		"extern hidden(x: i64) -> i64\n":                                        "M::hidden(1)",
		"struct Hidden:\n            x: i64\n":                                  "M::Hidden{x: 1}.x",
		"module Hidden:\n            def inside() -> i64:\n                3\n": "M::Hidden::inside()",
	}
	program := func(section, word, declaration, use string) string {
		return "#line 1 main.elisa\nmodule M:\n    def before() -> i64:\n        2\n\n    " + section + "\n        " + word + declaration + "\ndef main() -> i64:\n    " + use + "\n"
	}
	for declaration, use := range declarations {
		name := strings.SplitN(declaration, "\n", 2)[0]
		public := program("public:", "", declaration, use)
		private := program("private:", "", declaration, use)
		marked := program("public:", "private ", declaration, use)
		if fresh := retainedDiagnostics(AnalyzeWithOptions(retainedParse(t, private), AnalyzeOptions{})); fresh == "" {
			t.Fatalf("%s: a private declaration is read outside its module", name)
		}
		for _, edit := range [][2]string{{public, private}, {private, public}, {public, marked}, {marked, public}} {
			_, retained := AnalyzeRetained(retainedParse(t, edit[0]), retainedParse(t, edit[0]), []byte(edit[0]), AnalyzeOptions{})
			if retained == nil {
				t.Fatalf("%s: the analysis was not retained", name)
			}
			updated, err := retained.Update(retainedParse(t, edit[1]), retainedParse(t, edit[1]), []byte(edit[1]))
			if err != nil {
				continue
			}
			fresh := AnalyzeWithOptions(retainedParse(t, edit[1]), AnalyzeOptions{})
			if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
				t.Errorf("%s: diverged\n got:\n%s\nwant:\n%s", name, got, want)
			}
		}
	}
}

// Every word before a keyword belongs to the declaration, and not to the one above it.
func TestADeclarationStartsWithTheWordsBeforeIt(t *testing.T) {
	for _, declaration := range []string{
		"private def f() -> i64:\n    1\n",
		"@inline\ndef f() -> i64:\n    1\n",
		"private @[inline,\n  trusted]\ndef f() -> i64:\n    1\n",
		"@[\n  inline\n]\ndef f() -> i64:\n    1\n",
		"ghost def f(x: i64) -> i64:\n    x\n",
		"linear struct S:\n    x: i64\n",
		"private struct S:\n    x: i64\n",
		"packed enum E:\n    A(x: i64)\n    B\n",
		"const enum E of u8:\n    A\n",
		"const module E:\n    A: i64 = 1\n",
		"private const C: i64 = 1\n",
		"@link_name(\"g\")\nextern f(x: i64) -> i64\n",
		"private module M:\n    const C: i64 = 1\n",
		"private extend M:\n    const C: i64 = 1\n",
		"private alias A = i64\n",
	} {
		const above = "const ABOVE: i64 = 1\n"
		source := above + "\n" + declaration
		file := retainedParse(t, source)
		if got := retainedSpans(file.Decls, []byte(source)); len(got) < 2 || got[0] != above+"\n" {
			t.Errorf("%q: the declaration above has the text %q", declaration, got)
		}
	}
}
