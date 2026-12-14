package parser

import (
	"strings"
	"testing"

	"elisacore/src/ast"
)

const producerSource = `
@resumable
def produce(value: i64, trace: mutable Trace&) -> Suspension[Saved, bool, i64, Trace]:
    trace.events <- trace.events * 10 + 1
    saved: Saved = Saved{local: value + 1, factor: 2}
    defer block:
        trace.events <- trace.events * 10 + saved.factor
    reply: bool = suspend(saved)
    saved.local * saved.factor if reply else 0
`

func TestResumptionSplit(t *testing.T) {
	f, errs := parseSourceFile(t, producerSource)
	if len(errs) != 0 || len(f.Decls) != 3 {
		t.Fatalf("%v %v", errs, f.Decls)
	}
	for i, name := range []string{"produce", "produce$cancel", "produce$resume"} {
		if d := f.Decls[i].(*ast.FuncDecl); d.Name != name {
			t.Fatalf("got %s, want %s", d.Name, name)
		}
	}
}

func TestRejectUnsupportedSuspensions(t *testing.T) {
	for _, tc := range []struct{ from, to, diagnostic string }{
		{"suspend(saved)", "suspend(saved, child())", "requires a Chain"},
		{"suspend(saved)", "suspend(saved, a, b)", "immutable typed reply"},
		{"suspend(saved)", "suspend()", "immutable typed reply"},
		{"suspend(saved)", "suspend(make())", "named frame"},
		{"suspend(saved)", "ask(saved)", "top-level suspend"},
		{"defer block:", "if true:", "preceding defer"},
		{"@resumable", "@resumable(extra)", "ordinary function"},
	} {
		t.Run(tc.to, func(t *testing.T) {
			_, errs := parseSourceFile(t, strings.Replace(producerSource, tc.from, tc.to, 1))
			if !strings.Contains(strings.Join(errs, "\n"), tc.diagnostic) {
				t.Fatalf("expected %q, got %v", tc.diagnostic, errs)
			}
		})
	}
}
