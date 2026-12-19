package parser

import (
	"os"
	"strings"
	"testing"

	"elisacore/src/lexer"
)

// The parser tests exercise the Arena type the standard library keeps to itself.
func init() {
	_ = os.Setenv("ELISACORE_STD_INTERNALS", "1")
}

func parseErrorsForStdInternals(t *testing.T, filename string) string {
	t.Helper()
	source := "def keep(arena: mutable Arena&) -> void:\n    pass\n"
	p := New(lexer.New(filename, []byte(source)).Tokenize())
	p.ParseFile(filename)
	return strings.Join(p.Errors(), "\n")
}

func TestArenaTypeIsRefusedInUserSource(t *testing.T) {
	t.Setenv("ELISACORE_STD_INTERNALS", "")
	all := parseErrorsForStdInternals(t, "user.elisa")
	if !strings.Contains(all, "`Arena` is internal to the standard library") {
		t.Fatalf("user source naming Arena must be refused, got:\n%s", all)
	}
}

func TestArenaTypeIsAllowedInStandardLibrarySource(t *testing.T) {
	t.Setenv("ELISACORE_STD_INTERNALS", "")
	if all := parseErrorsForStdInternals(t, "/runtime/elisacore_std/arena.elisa"); all != "" {
		t.Fatalf("the standard library may name Arena, got:\n%s", all)
	}
}
