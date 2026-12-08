package unparse_test

import (
	"strings"
	"testing"

	"elisacore/src/lexer"
	"elisacore/src/parser"
	"elisacore/src/unparse"
)

// An error variant's payload prints as written: a named payload as `name: T`, an unnamed
// one as its type alone, so the formatted file parses back to the same text.
func TestErrorPayloadsPrintAsWritten(t *testing.T) {
	const source = "error Failure:\n" +
		"    Number(i64)\n" +
		"    Pair(i32, i64)\n" +
		"    Named(code: i64)\n"
	format := func(text string) string {
		t.Helper()
		p := parser.New(lexer.New("error_payloads.elisa", []byte(text)).Tokenize())
		file := p.ParseFile("error_payloads.elisa")
		if len(p.Errors()) != 0 {
			t.Fatalf("parse %q: %v", text, p.Errors())
		}
		return unparse.FormatFile(file)
	}
	formatted := format(source)
	for _, line := range []string{"    Number(i64)\n", "    Pair(i32, i64)\n", "    Named(code: i64)\n"} {
		if !strings.Contains(formatted, line) {
			t.Fatalf("payload line %q missing from:\n%s", strings.TrimSpace(line), formatted)
		}
	}
	if again := format(formatted); again != formatted {
		t.Fatalf("formatted error payloads changed on round trip:\n%s", again)
	}
}
