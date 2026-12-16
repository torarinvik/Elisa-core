package parser

import (
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

func TestParenthesizedConditionalBeforeComprehensionFilter(t *testing.T) {
	source := "[i for i in 0..<(limit if enabled else 0) if i > 1]"
	parser := New(lexer.New("test.elisa", []byte(source)).Tokenize())
	expression := parser.parseExpr()
	if errs := parser.Errors(); len(errs) != 0 {
		t.Fatalf("parse errors: %v", errs)
	}
	comprehension := expression.(*ast.ListComprehensionExpr)
	if _, ok := comprehension.RangeEnd.(*ast.ParenExpr).Inner.(*ast.TernaryExpr); !ok || comprehension.Filter == nil {
		t.Fatalf("expected a conditional range end and a separate filter: %#v", comprehension)
	}
}
