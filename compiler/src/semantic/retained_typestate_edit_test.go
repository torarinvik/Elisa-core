package semantic

import (
	"strings"
	"testing"
)

const retainedTypestateSource = `# These lines move the declarations below past the offsets of the source that the parser writes for
# the typestate, where a function of its own stands in every place that an edit here could have.
def before(value: i64) -> i64:
    value + 1

typestate Document:
    id: i64
    states: Closed, Open
    transition open_document: Closed -> Open
    transition read_document: Open -> Open

def valid(document: mutable Document[Closed]&) ensures document => Open:
    open_document(document)
    read_document(document)
`

// The functions of a typestate have positions in a source of their own. They must not cut the
// text of the user's functions short, or an edit below the cut goes unseen.
func TestRetainedUpdateSeesEditsBesideATypestate(t *testing.T) {
	unopened := strings.Replace(retainedTypestateSource, "    open_document(document)\n", "", 1)
	wrong := strings.Replace(retainedTypestateSource, "value + 1", "value + unknown", 1)
	short := retainedTypestateSource[strings.Index(retainedTypestateSource, "typestate Document"):]
	shortUnopened := strings.Replace(short, "    open_document(document)\n", "", 1)
	for name, sources := range map[string][]string{
		"below":           {retainedTypestateSource, unopened, retainedTypestateSource},
		"above":           {retainedTypestateSource, wrong, retainedTypestateSource},
		"first in a file": {short, shortUnopened, short},
	} {
		t.Run(name, func(t *testing.T) {
			refusals := updateMatchesFreshAnalysis(t, sources...)
			if refusals[0] != 0 || refusals[1] == 0 || refusals[2] != 0 {
				t.Fatalf("refusals by version: %v", refusals)
			}
		})
	}
}

// An edit of the typestate itself is followed rightly or not at all.
func TestRetainedUpdateSeesEditsOfATypestate(t *testing.T) {
	for name, edit := range map[string][2]string{
		"field":      {"id: i64", "id: i32"},
		"order":      {"states: Closed, Open", "states: Open, Closed"},
		"terminal":   {"    transition open", "    terminal: Open\n    transition open"},
		"transition": {"open_document: Closed -> Open", "open_document: Closed -> Closed"},
	} {
		t.Run(name, func(t *testing.T) {
			before := retainedTypestateSource
			after := strings.Replace(before, edit[0], edit[1], 1)
			_, state := AnalyzeRetained(retainedParse(t, before), retainedParse(t, before), []byte(before), AnalyzeOptions{})
			updated, err := state.Update(retainedParse(t, after), retainedParse(t, after), []byte(after))
			if err != nil {
				return
			}
			fresh := AnalyzeWithOptions(retainedParse(t, after), AnalyzeOptions{})
			if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want || state.LastStats.Changed == 0 {
				t.Fatalf("%d changed; the update says\n%s\na fresh analysis says\n%s", state.LastStats.Changed, got, want)
			}
		})
	}
}
