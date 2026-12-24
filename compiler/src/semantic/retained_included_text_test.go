package semantic

import (
	"fmt"
	"strings"
	"testing"
)

// A struct's fields and a function's body may be spliced in from an included
// file. Editing only that file changes the declaration.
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
			name: "enum members",
			before: "#line 1 main.elisa\nconst enum Kind of u16:\n#line 1 members.elisa\n    First\n    Last\n#line 3 main.elisa\n\n" +
				"def read(kind: Kind) -> bool:\n    kind == Kind.Last\n",
			after: "#line 1 main.elisa\nconst enum Kind of u16:\n#line 1 members.elisa\n    First\n    Middle\n    Last\n#line 3 main.elisa\n\n" +
				"def read(kind: Kind) -> bool:\n    kind == Kind.Last\n",
		},
		{
			name: "function body",
			before: "#line 1 main.elisa\ndef value() -> bool:\n#line 1 body.elisa\n    return true\n#line 3 main.elisa\n\n" +
				"def other() -> i64:\n    1\n",
			after: "#line 1 main.elisa\ndef value() -> bool:\n#line 1 body.elisa\n    return false\n#line 3 main.elisa\n\n" +
				"def other() -> i64:\n    1\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			retained := retainedUpdatesAgreeWithFreshAnalyses(t, c.before, c.after, c.before)
			if retained.LastStats.Changed == 0 {
				t.Fatalf("the update reused the declaration around the edited include: %+v", retained.LastStats)
			}
		})
	}
}

// retainedUpdatesAgreeWithFreshAnalyses analyzes the first source and updates it to each of the
// others in turn.
func retainedUpdatesAgreeWithFreshAnalyses(t *testing.T, sources ...string) *RetainedAnalysis {
	t.Helper()
	options := AnalyzeOptions{}
	_, retained := AnalyzeRetained(retainedParse(t, sources[0]), retainedParse(t, sources[0]), []byte(sources[0]), options)
	if retained == nil {
		t.Fatal("analysis was not retained")
	}
	for step, source := range sources[1:] {
		updated, err := retained.Update(retainedParse(t, source), retainedParse(t, source), []byte(source))
		if err != nil {
			t.Fatalf("step %d fell back: %v", step, err)
		}
		fresh := AnalyzeWithOptions(retainedParse(t, source), options)
		if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
			t.Fatalf("step %d diverged\n got:\n%s\nwant:\n%s", step, got, want)
		}
		assertSameDeclarations(t, fresh, updated)
		if got, want := retainedLoweredOutline(updated.ActiveFile()), retainedLoweredOutline(fresh.ActiveFile()); got != want {
			t.Fatalf("step %d lists\n%s\na fresh analysis lists\n%s", step, got, want)
		}
	}
	return retained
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

// Lines added inside an included body, or after it in the body around it, move the messages of
// the function that holds them and no others.
func TestRetainedAnalysisFollowsLinesInsideAnIncludedBody(t *testing.T) {
	const before = "#line 1 main.elisa\ndef tell(x: i64) -> i64 can[Console.Format]:\n    x + 1\n\n" +
		"def outer(x: i64) -> i64:\n    first: i64 = tell(x)\n" +
		"#line 1 body.elisa\n    second: i64 = tell(first)\n    third: i64 = tell(second)\n" +
		"#line 7 main.elisa\n    return tell(third)\n\ndef last(x: i64) -> i64:\n    return tell(x)\n"
	edit := func(old, new string) func(string) string {
		return func(source string) string { return strings.Replace(source, old, new, 1) }
	}
	options := AnalyzeOptions{}
	for _, c := range []struct {
		name     string
		edit     func(string) string
		analyzed int
	}{
		{"above the included text", edit("    second", "# a line\n    second"), 1},
		{"inside the included text", edit("    third", "# a line\n    third"), 1},
		{"after it", edit("    return tell(third)", "# a line\n    return tell(third)"), 1},
		{"above the function", func(source string) string {
			return strings.Replace(edit("def tell", "# a line\ndef tell")(source), "#line 7", "#line 8", 1)
		}, 0},
	} {
		after := c.edit(before)
		_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), options)
		updated, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after))
		if err != nil {
			t.Errorf("%s: fell back: %v", c.name, err)
			continue
		}
		fresh := AnalyzeWithOptions(retainedParse(t, after), options)
		want := retainedDiagnostics(fresh)
		if !strings.Contains(want, "body.elisa:") || !strings.Contains(want, "main.elisa:") {
			t.Fatalf("%s: the functions have no messages in both files:\n%s", c.name, want)
		}
		if got := retainedDiagnostics(updated); got != want {
			t.Errorf("%s: diverged\n got:\n%s\nwant:\n%s", c.name, got, want)
		}
		if retained.LastStats.Changed != c.analyzed {
			t.Errorf("%s: analyzed %d functions again, want %d", c.name, retained.LastStats.Changed, c.analyzed)
		}
	}
}

// Members that come from included files take their new lines when a comment above them moves
// them, and no function is analyzed again for it.
func TestRetainedAnalysisFollowsLinesOfIncludedMembers(t *testing.T) {
	const before = "#line 1 kinds.elisa\nconst enum Kind of u8:\n#line 1 early.elisa\n    First\n    Second\n#line 1 late.elisa\n    Third\n\n#line 4 kinds.elisa\nstruct Entry:\n#line 1 fields.elisa\n    kind: Kind\n    value: i64\n\n#line 1 main.elisa\ndef value_of(entry: Entry) -> i64:\n    entry.value if entry.kind == Kind.Third else 0\n"
	after := strings.NewReplacer("#line 1 early.elisa\n", "#line 1 early.elisa\n    # more\n", "    Third\n", "\n\n    Third\n", "    value: i64\n", "    # its value\n    value: i64\n").Replace(before)
	after = strings.Replace(after, "    Second\n", "    # more\n    Second\n", 1)
	options := AnalyzeOptions{}
	_, retained := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), options)
	updated, err := retained.Update(retainedParse(t, after), retainedParse(t, after), []byte(after))
	if err != nil {
		t.Fatal(err)
	}
	if retained.LastStats.Changed != 0 {
		t.Errorf("analyzed %d functions again", retained.LastStats.Changed)
	}
	places := func(result *Result) string {
		var out strings.Builder
		for _, member := range result.analyzer.namedTypes["Kind"].(*ConstEnumType).Decl.Members {
			fmt.Fprintf(&out, "%s %s:%d\n", member.Name, member.Position.File, member.Position.Line)
		}
		for _, field := range result.analyzer.namedTypes["Entry"].(*StructType).Decl.Fields {
			fmt.Fprintf(&out, "%s %s:%d\n", field.Name, field.Position.File, field.Position.Line)
		}
		return out.String()
	}
	fresh := AnalyzeWithOptions(retainedParse(t, after), options)
	if got, want := places(updated), places(fresh); got != want || !strings.Contains(want, "Second early.elisa:4") {
		t.Errorf("the members stand at\n%s\na fresh analysis has them at\n%s", got, want)
	}
}
