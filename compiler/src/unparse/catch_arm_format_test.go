package unparse_test

import (
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/parser"
	"elisacore/src/unparse"
)

// A catch arm prints its error variant as written: the error set through its module path
// (`::`), the variant with `.`, and the payload binders in parentheses.
func TestCatchArmsKeepModulePathAndPayloadBinders(t *testing.T) {
	const source = "module Local:\n" +
		"    error Fault:\n" +
		"        Broken\n" +
		"        Extra(code: i64, detail: i64)\n" +
		"    extern load() -> i64 error[Local::Fault]\n" +
		"\n" +
		"def run() -> i64:\n" +
		"    catch Local::load():\n" +
		"        value:\n" +
		"            return value\n" +
		"        Local::Fault.Broken:\n" +
		"            return 1\n" +
		"        Local::Fault.Extra(code, detail):\n" +
		"            return code + detail\n" +
		"    return 0\n"
	parse := func(text string) *ast.File {
		t.Helper()
		const filename = "catch_arms.elisa"
		p := parser.New(lexer.New(filename, []byte(text)).Tokenize())
		file := p.ParseFile(filename)
		if len(p.Errors()) != 0 {
			t.Fatalf("parse %q: %v", text, p.Errors())
		}
		return file
	}

	formatted := unparse.FormatFile(parse(source))
	for _, arm := range []string{"        Local::Fault.Broken:\n", "        Local::Fault.Extra(code, detail):\n"} {
		if !strings.Contains(formatted, arm) {
			t.Fatalf("catch arm %q missing from:\n%s", strings.TrimSpace(arm), formatted)
		}
	}
	if again := unparse.FormatFile(parse(formatted)); again != formatted {
		t.Fatalf("formatted catch arms changed on round trip:\n%s", again)
	}
}
