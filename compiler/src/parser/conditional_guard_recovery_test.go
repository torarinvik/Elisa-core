package parser

import (
	"testing"

	"elisacore/src/ast"
)

// An `else` inside brackets in a conditional's condition belongs to the expression in the
// brackets; only one outside them ends the condition.
func TestParseRecoveryElseInsideConditionalGuardBrackets(t *testing.T) {
	for _, condition := range []string{
		"not same(try load(true) else -1, -1)",
		"same(-1, try load(true) else -1)",
		"same(left: try load(true) else -1, right: -1)",
		"same(get find(1) else -1, -1)",
		"same(try load(true) else -1, get find(1) else -1)",
		"same(same(try load(true) else -1, -1).i64(), 1)",
		"same[i64](try load(true) else -1, -1)",
		"box.same(try load(true) else -1, -1)",
		"flags[try load(true) else 0]",
		"values[0:get find(1) else 1].count > 0",
		"[0, try load(true) else -1].count > 0",
		"{try load(true) else -1}.count > 0",
		"{1: get find(1) else -1}.count > 0",
		"Pair{left: try load(true) else -1, right: 1}.valid",
		"(try load(true) else -1) != -1",
		"(1, get find(1) else -1) == (1, 2)",
		"same(1 if flags[0] else try load(true) else -1, -1)",
	} {
		for _, alternative := range []string{"", " else 2"} {
			source := "def select() -> i64:\n    return 1 if " + condition + alternative + "\n    return 0\n"
			file, errs := parseSourceFile(t, source)
			if len(errs) != 0 {
				t.Errorf("%s%s: %v", condition, alternative, errs)
				continue
			}
			if alternative == "" {
				continue
			}
			value := file.Decls[0].(*ast.FuncDecl).Body[0].(*ast.ReturnStmt).Value
			ternary, ok := value.(*ast.TernaryExpr)
			if !ok {
				t.Errorf("%s: expected a conditional, got %T", condition, value)
				continue
			}
			if alt, ok := ternary.Alt.(*ast.IntLit); !ok || alt.Value != "2" {
				t.Errorf("%s: the conditional lost its alternative: %#v", condition, ternary.Alt)
			}
		}
	}
}

// Closed brackets do not hide the end of the condition.
func TestParseConditionalElseAfterClosedGuardBrackets(t *testing.T) {
	for _, condition := range []string{
		"try load(true)",
		"get find(1)",
		"try load(get find(1) else 0)",
		"flags[get find(1) else 0]",
	} {
		file, errs := parseSourceFile(t, "def select() -> i64:\n    return 1 if "+condition+" else 2\n")
		if len(errs) != 0 {
			t.Errorf("%s: %v", condition, errs)
			continue
		}
		value := file.Decls[0].(*ast.FuncDecl).Body[0].(*ast.ReturnStmt).Value
		if _, ok := value.(*ast.TernaryExpr); !ok {
			t.Errorf("%s: expected a conditional, got %T", condition, value)
		}
	}
}
