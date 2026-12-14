package parser

import (
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// rangeQueryLoop returns the counting loop a range query lowers to, from the value of the
// function's single return statement.
func rangeQueryLoop(t *testing.T, value ast.Expr) *ast.ForStmt {
	t.Helper()
	block, ok := value.(*ast.ExprBlock)
	if !ok || len(block.Stmts) != 2 {
		t.Fatalf("expected a two-statement value block, got %T %#v", value, value)
	}
	loop, ok := block.Stmts[1].(*ast.ForStmt)
	if !ok {
		t.Fatalf("expected a counting loop, got %T", block.Stmts[1])
	}
	return loop
}

func TestParseRangeQueryLowersToCountingLoop(t *testing.T) {
	cases := []struct {
		source  string
		op      lexer.TokenKind
		negated bool
	}{
		{"any index in 0..<count where index == 3", lexer.TOKEN_RANGE_LT, false},
		{"all index in 0..=count where index < 9", lexer.TOKEN_RANGE_LT, true},
		{"any index in count..>0 where index == 3", lexer.TOKEN_RANGE_GT, false},
	}
	for _, testCase := range cases {
		file, errs := parseSourceFile(t, "def probe(count: i64) -> bool:\n    return "+testCase.source+"\n")
		if len(errs) != 0 {
			t.Fatalf("%s: unexpected parser errors: %v", testCase.source, errs)
		}
		ret := firstBodyStmtThroughAutoRegion(t, file.Decls[0].(*ast.FuncDecl)).(*ast.ReturnStmt)
		loop := rangeQueryLoop(t, ret.Value)
		if loop.Name != "index" || loop.Op != testCase.op {
			t.Fatalf("%s: unexpected loop %#v", testCase.source, loop)
		}
		decision := loop.Body[0].(*ast.IfStmt).Cond
		_, negated := decision.(*ast.UnaryExpr)
		if negated != testCase.negated {
			t.Fatalf("%s: decision negation = %v, want %v", testCase.source, negated, testCase.negated)
		}
	}
}

func TestParseRangeCountLowersToTallyLoop(t *testing.T) {
	file, errs := parseSourceFile(t, "def probe(limit: i64) -> usize:\n    return count index in 0..<limit where index % 2 == 0\n")
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	ret := firstBodyStmtThroughAutoRegion(t, file.Decls[0].(*ast.FuncDecl)).(*ast.ReturnStmt)
	block := ret.Value.(*ast.ExprBlock)
	declaration := block.Stmts[0].(*ast.VarDeclStmt)
	if declaration.Type.(*ast.NamedType).Name != "usize" {
		t.Fatalf("expected a usize tally, got %#v", declaration.Type)
	}
	loop := rangeQueryLoop(t, ret.Value)
	tally := loop.Body[0].(*ast.IfStmt).Then[0]
	if _, ok := tally.(*ast.AugAssignStmt); !ok || loop.Name != "index" {
		t.Fatalf("expected `index` to drive a `+=` tally, got %#v", loop)
	}
}

func TestParseNestedRangeQuery(t *testing.T) {
	file, errs := parseSourceFile(t, "def probe(values: darray[i64]) -> bool:\n    return any first in 0..<values.count where (any second in 0..<first where values[first] == values[second])\n")
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	ret := firstBodyStmtThroughAutoRegion(t, file.Decls[0].(*ast.FuncDecl)).(*ast.ReturnStmt)
	outer := rangeQueryLoop(t, ret.Value)
	inner := outer.Body[0].(*ast.IfStmt).Cond
	if paren, ok := inner.(*ast.ParenExpr); ok {
		inner = paren.Inner
	}
	if rangeQueryLoop(t, inner).Name != "second" {
		t.Fatalf("expected the inner query to bind second")
	}
}

func TestParseRangeQueryRejectsFormsWithoutRangeMeaning(t *testing.T) {
	cases := map[string]string{
		"sum index in 0..<limit where index > 1":    "`sum` has no range form",
		"any index in 0..<limit..2 where index > 1": "takes no step",
		"any index in 0..limit where index > 1":     "ambiguous bare `..` range",
	}
	for source, want := range cases {
		_, errs := parseSourceFile(t, "def probe(limit: i64) -> bool:\n    value = "+source+"\n    return true\n")
		if !strings.Contains(strings.Join(errs, "\n"), want) {
			t.Fatalf("%s: expected %q, got %v", source, want, errs)
		}
	}
}
