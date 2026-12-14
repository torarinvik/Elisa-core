package parser

import (
	"strings"
	"testing"

	"elisacore/src/ast"
)

func TestParseUnifiedElseRecoveryClauses(t *testing.T) {
	file, errs := parseSourceFile(t, `
error FileError:
	NotFound

extern read_value() -> i64 error[FileError]

def fallback_value(maybe: i64?) -> i64:
	propagated: i64 = try read_value()
	y: i64 = try read_value() else err:
		return 1
	return propagated + y
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn, ok := file.Decls[2].(*ast.FuncDecl)
	if !ok {
		t.Fatalf("expected function decl, got %T", file.Decls[2])
	}
	propagatedDecl, ok := fn.Body[0].(*ast.VarDeclStmt)
	if !ok {
		t.Fatalf("expected propagation local declaration, got %T", fn.Body[0])
	}
	propagatedExpr, ok := propagatedDecl.Value.(*ast.TryExpr)
	if !ok || propagatedExpr.Recovery != nil || propagatedExpr.Fallback != nil {
		t.Fatalf("expected bare try propagation expression, got %#v", propagatedDecl.Value)
	}
	yDecl, ok := fn.Body[1].(*ast.VarDeclStmt)
	if !ok {
		t.Fatalf("expected second local declaration, got %T", fn.Body[1])
	}
	yExpr, ok := yDecl.Value.(*ast.TryExpr)
	if !ok || yExpr.Recovery == nil || yExpr.Recovery.Kind != ast.RecoveryBlock || yExpr.Recovery.Binding != "err" {
		t.Fatalf("expected try else error-binding block recovery, got %#v", yDecl.Value)
	}
}

func TestParseImplicitElseUnwrapRejected(t *testing.T) {
	file, errs := parseSourceFile(t, `
error FileError:
	NotFound

def fallback_value(maybe: i64?) -> i64:
	x: i64 = maybe else return 0
	y: i64 = maybe else raise FileError.NotFound
	maybe else void
	return x + y
`)
	if len(errs) == 0 {
		t.Fatal("expected implicit `else` unwrap spellings to be rejected")
	}
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "implicit `else` unwrap has been removed") || !strings.Contains(joined, "`get <expr> else ...`") {
		t.Fatalf("expected implicit-else removal diagnostic, got: %s", joined)
	}
	fn, ok := file.Decls[1].(*ast.FuncDecl)
	if !ok {
		t.Fatalf("expected function decl, got %T", file.Decls[1])
	}
	xDecl, ok := fn.Body[0].(*ast.VarDeclStmt)
	if !ok {
		t.Fatalf("expected first local declaration, got %T", fn.Body[0])
	}
	xExpr, ok := xDecl.Value.(*ast.UnwrapElseExpr)
	if !ok || !xExpr.LegacyImplicitElse || xExpr.Recovery == nil || xExpr.Recovery.Kind != ast.RecoveryReturn {
		t.Fatalf("expected flagged else-return unwrap recovery, got %#v", xDecl.Value)
	}
	yDecl, ok := fn.Body[1].(*ast.VarDeclStmt)
	if !ok {
		t.Fatalf("expected second local declaration, got %T", fn.Body[1])
	}
	yExpr, ok := yDecl.Value.(*ast.UnwrapElseExpr)
	if !ok || !yExpr.LegacyImplicitElse || yExpr.Recovery == nil || yExpr.Recovery.Kind != ast.RecoveryRaise {
		t.Fatalf("expected flagged else-raise unwrap recovery, got %#v", yDecl.Value)
	}
	exprStmt, ok := fn.Body[2].(*ast.ExprStmt)
	if !ok {
		t.Fatalf("expected expression statement, got %T", fn.Body[2])
	}
	voidExpr, ok := exprStmt.Expr.(*ast.UnwrapElseExpr)
	if !ok || !voidExpr.LegacyImplicitElse || voidExpr.Recovery == nil || voidExpr.Recovery.Kind != ast.RecoveryVoid {
		t.Fatalf("expected flagged else-void unwrap recovery, got %#v", exprStmt.Expr)
	}
}

// The legacy `try? ... default` recovery form has been removed: it is now a hard parser error
// pointing at the modern `try ... else ...`.
func TestParseTryQuestionDefaultRejected(t *testing.T) {
	_, errs := parseSourceFile(t, `
extern read_value() -> i64

def f() -> i64:
	return try? read_value() default 2
`)
	if len(errs) == 0 {
		t.Fatalf("expected `try? ... default` to be rejected")
	}
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "try? ... default") || !strings.Contains(joined, "try ... else") {
		t.Fatalf("expected a `try? ... default` removal diagnostic, got: %s", joined)
	}
}

// `else continue` / `else break` leave the loop iteration from a `get` or `try`: a
// binding-less block of that one statement, on the statement's own line.
func TestParseLoopExitElseRecovery(t *testing.T) {
	file, errs := parseSourceFile(t, `
def total(values: darray[i64?]) -> i64:
	sum: mutable i64 = 0
	for maybe in values |sum|:
		value: i64 = get maybe else continue
		sum <- sum + value
	for maybe in values |sum|:
		value: i64 = get maybe else break
		sum <- sum + value
	return sum
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn := file.Decls[0].(*ast.FuncDecl)
	for index, want := range []string{"continue", "break"} {
		// A loop with captured state is wrapped in `if true:`.
		wrapper, ok := fn.Body[1+index].(*ast.IfStmt)
		if !ok || len(wrapper.Then) != 1 {
			t.Fatalf("loop %d: expected the captured-loop wrapper, got %#v", index, fn.Body[1+index])
		}
		loop, ok := wrapper.Then[0].(*ast.IterForStmt)
		if !ok || len(loop.Body) != 2 {
			t.Fatalf("loop %d: expected a two-statement for loop, got %#v", index, wrapper.Then[0])
		}
		decl := loop.Body[0].(*ast.VarDeclStmt)
		get, ok := decl.Value.(*ast.GetExpr)
		if !ok || get.Recovery == nil || get.Recovery.Kind != ast.RecoveryBlock || get.Recovery.Binding != "" || len(get.Recovery.Body) != 1 {
			t.Fatalf("%s: expected a binding-less one-statement block recovery, got %#v", want, decl.Value)
		}
		switch get.Recovery.Body[0].(type) {
		case *ast.ContinueStmt:
			if want != "continue" {
				t.Fatalf("expected break, got continue")
			}
		case *ast.BreakStmt:
			if want != "break" {
				t.Fatalf("expected continue, got break")
			}
		default:
			t.Fatalf("%s: unexpected recovery statement %T", want, get.Recovery.Body[0])
		}
	}
}

func TestParenthesizedGetRecovery(t *testing.T) {
	file, errs := parseSourceFile(t, `
def unpack(x: i64?) -> i64:
    return get (identity(x)) else 0

def ordinary(x: i64) -> i64:
    return get(x)
`)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	value := func(i int) ast.Expr { return file.Decls[i].(*ast.FuncDecl).Body[0].(*ast.ReturnStmt).Value }
	if get, ok := value(0).(*ast.GetExpr); !ok || get.Recovery == nil {
		t.Fatalf("expected get with recovery, got %#v", value(0))
	}
	if _, ok := value(1).(*ast.CallExpr); !ok {
		t.Fatalf("expected ordinary call, got %T", value(1))
	}
}
