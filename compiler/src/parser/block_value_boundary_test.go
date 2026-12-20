package parser

import (
	"testing"

	"elisacore/src/ast"
)

// An indented block form used as a value (a loop expression, a multi-line match) ends on a
// DEDENT. What follows that boundary is the next statement, never an operator applied to the
// block, so a value block may follow a loop expression with a last value of its own that
// starts with `for`, `(`, `[` or `-`.

// The value block bound by the first `name: T = ...` or `a, b = ...` in the first function.
func firstValueBlock(t *testing.T, src string) *ast.ExprBlock {
	t.Helper()
	file, errs := parseSourceFile(t, src)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok {
		t.Fatalf("first declaration is %T, want *ast.FuncDecl", file.Decls[0])
	}
	for _, stmt := range fn.Body {
		var value ast.Expr
		switch binding := stmt.(type) {
		case *ast.VarDeclStmt:
			value = binding.Value
		case *ast.TupleBindStmt:
			value = binding.Value
		default:
			continue
		}
		if block, ok := value.(*ast.ExprBlock); ok {
			return block
		}
	}
	t.Fatalf("no value block in the first function")
	return nil
}

func TestValueBlockLoopAfterLoopExpressionIsItsLastValue(t *testing.T) {
	block := firstValueBlock(t, `def summed(count: u32) -> u32:
    before: u32 =
        whole: u32 = for each in 0..<count |total: u32 = 0| -> total:
            total <- total + each
        for each in 0..<count |total: u32 = whole| -> total:
            total <- total + each
    before
`)
	if len(block.Stmts) != 1 {
		t.Fatalf("value block has %d statements before its value, want the loop binding", len(block.Stmts))
	}
	if _, ok := block.Value.(*ast.ExprBlock); !ok {
		t.Fatalf("last value is %T, want the loop expression", block.Value)
	}
}

func TestTupleBlockTupleAfterLoopExpressionIsItsLastValue(t *testing.T) {
	block := firstValueBlock(t, `def solved(count: i32) -> i32:
    joined, inverted =
        forked: i32 = count
        inverted: i32 = for layer in 0..<3 |status: i32 = forked| -> status:
            status <- status + layer
        (forked * 2, inverted)
    inverted + joined
`)
	if len(block.Stmts) != 2 {
		t.Fatalf("value block has %d statements before its value, want the two bindings", len(block.Stmts))
	}
	if _, ok := block.Value.(*ast.TupleExpr); !ok {
		t.Fatalf("last value is %T, want the tuple", block.Value)
	}
}

func TestValueBlockArrayAfterLoopExpressionIsItsLastValue(t *testing.T) {
	block := firstValueBlock(t, `def summed(count: i32) -> i32:
    before: i32[2] =
        whole: i32 = for step in 0..<count |total: i32 = 0| -> total:
            total <- total + step
        [whole, 1]
    before[0]
`)
	if _, ok := block.Value.(*ast.ListLitExpr); !ok {
		t.Fatalf("last value is %T, want the array literal", block.Value)
	}
}

func TestValueBlockNegationAfterLoopExpressionIsItsLastValue(t *testing.T) {
	block := firstValueBlock(t, `def summed(count: i32) -> i32:
    before: i32 =
        whole: i32 = for step in 0..<count |total: i32 = 0| -> total:
            total <- total + step
        -whole
    before
`)
	negation, ok := block.Value.(*ast.UnaryExpr)
	if !ok {
		t.Fatalf("last value is %T, want the negation", block.Value)
	}
	if operand, ok := negation.Operand.(*ast.Ident); !ok || operand.Name != "whole" {
		t.Fatalf("negation operand is %#v, want the identifier whole", negation.Operand)
	}
}

func TestCompoundAssignmentValueBlock(t *testing.T) {
	for _, operator := range []string{"+=", "-=", "*=", "/=", "%=", "^=", "|=", "&=", "<<=", ">>="} {
		source := "def update(keep: bool) -> i32:\n" +
			"    value: mutable i32 = 1\n" +
			"    value " + operator + "\n" +
			"        delta = 2\n" +
			"        delta if keep else 1\n" +
			"    value += 1 if keep\n" +
			"    value\n"
		file, errs := parseSourceFile(t, source)
		if len(errs) != 0 {
			t.Fatalf("%s: %v", operator, errs)
		}
		body := file.Decls[0].(*ast.FuncDecl).Body
		if len(body) != 4 {
			t.Fatalf("%s swallowed a following statement: %d statements", operator, len(body))
		}
		assignment := body[1].(*ast.AugAssignStmt)
		if _, ok := assignment.Value.(*ast.ExprBlock); !ok {
			t.Fatalf("%s: expected a value block, got %T", operator, assignment.Value)
		}
	}
}

func TestCompoundAssignmentRequiresBlockValue(t *testing.T) {
	_, errs := parseSourceFile(t, "def bad() -> i32:\n    n: mutable i32 = 0\n    n +=\n        x = 1\n    n\n")
	if len(errs) == 0 {
		t.Fatal("accepted a block ending in a declaration")
	}
}
