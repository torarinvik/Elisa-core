//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

func TestExplicitProtocolArguments(t *testing.T) {
	const source = `
protocol Source[T]:
    type Cursor
    def read(self: Self&, cursor: Cursor) -> T

struct Stream:
    value: i64

impl Source[i64] for Stream:
    type Cursor = usize
    def read(self: Stream&, cursor: usize) -> i64:
        self.value
`
	analyzeTreeTestSource(t, "source.elisa", source)
	for args, want := range map[string]string{
		"bool":      "expects",
		"i64, bool": "wrong number of type arguments",
	} {
		bad := strings.Replace(source, "Source[i64]", "Source["+args+"]", 1)
		result := analyzeTreeTestSourceWithSemanticErrors(t, "source.elisa", bad)
		if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, want) {
			t.Errorf("expected %q for %s, got %s", want, args, errors)
		}
	}
}
