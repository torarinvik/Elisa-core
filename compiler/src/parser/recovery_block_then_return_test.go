package parser

import (
	"testing"

	"elisacore/src/ast"
)

// A `try`/`get` statement whose `else err:` recovery is an indented block is complete at
// that block's end. A `return` on the following line starts a new statement; it is not the
// `value return if condition` guard spelling.
func TestRecoveryBlockStatementThenReturn(t *testing.T) {
	sources := []string{
		"def probe() -> i64:\n    try maybe() else err:\n        return 2\n    return 1\n",
		"def probe(n: i64) -> i64:\n    result: i64 = match n:\n        1:\n            try maybe() else err:\n                pass\n            return 1\n        _:\n            0\n    return result\n",
		"def probe(x: i64?) -> i64:\n    get x else missing:\n        return 2\n    return 1\n",
	}
	for _, src := range sources {
		file, errs, _ := parseSourceWithNotices(t, src)
		if len(errs) != 0 {
			t.Fatalf("parse errors for %q: %v", src, errs)
		}
		probe, ok := file.Decls[0].(*ast.FuncDecl)
		if !ok {
			t.Fatalf("first declaration is %T, want a function", file.Decls[0])
		}
		last := probe.Body[len(probe.Body)-1]
		if _, isReturn := last.(*ast.ReturnStmt); !isReturn {
			t.Fatalf("last statement of %q is %T, want a return statement", src, last)
		}
	}
}
