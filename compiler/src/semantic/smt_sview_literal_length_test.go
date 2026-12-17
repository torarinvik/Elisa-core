//go:build cgo

package semantic

import (
	"fmt"
	"strings"
	"testing"

	"elisacore/src/ast"
)

func TestSMTViewLiteralArgumentLength(t *testing.T) {
	for _, tc := range []struct {
		literal string
		length  int
	}{
		{`""`, 0}, {`"abc"`, 3}, {`"é😺"`, 6}, {`"a\0b"`, 3},
	} {
		t.Run(tc.literal, func(t *testing.T) {
			source := fmt.Sprintf(`def length(view: sview) -> usize:
    ensure result == view.len
    return view.len

def literal_length() -> usize:
    ensure result == %d
    return length(%s)
`, tc.length, tc.literal)
			result := analyzeContractStrict(t, "view_literal_length.elisa", source)
			if len(result.Errors()) != 0 {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestSMTViewLiteralArgumentLengthRejectsWrongResult(t *testing.T) {
	result := analyzeContractStrict(t, "wrong_literal_length.elisa", `def length(view: sview) -> usize:
    ensure result == view.len
    return view.len

def wrong() -> usize:
    ensure result == 1
    return length("abc")
`)
	if ensureFailuresFor(result.Errors(), "wrong") == 0 {
		t.Fatalf("wrong literal length proved: %v", result.Errors())
	}
}

func TestSMTViewLiteralLengthBindingDoesNotExposeByteArray(t *testing.T) {
	literal := &ast.StringLit{Value: "abc"}
	a := &Analyzer{exprTypes: map[ast.Expr]Type{literal: &SViewType{}}}
	tr := a.newSMTTranslator(nil)
	env := map[string]string{}
	if !tr.bindSMTSViewLengthArg(env, "view", literal, nil) {
		t.Fatal("literal header must bind")
	}
	tr.calleeBodyDepth = 1
	object := &ast.Ident{Name: "view"}
	length, ok := tr.termEnv(&ast.FieldExpr{Object: object, Field: "len"}, env)
	if !ok || length != "3" {
		t.Fatalf("expected exact length 3, got %q, %v", length, ok)
	}
	if _, ok := tr.arrayTermEnv(object, env); ok {
		t.Fatal("length-only binding exposed a byte array")
	}
}

func TestSMTViewLiteralArgumentLengthDoesNotReadCallerProjection(t *testing.T) {
	for _, expected := range []int{3, 99} {
		source := fmt.Sprintf(`def length(view: sview) -> usize:
    ensure result == view.len
    return view.len

def shadowed() -> usize:
    ensure result == %d
    view: (len: usize, other: usize) = (len: 99.usize(), other: 0.usize())
    return length("abc")
`, expected)
		r := analyzeContractStrict(t, "literal_caller_projection.elisa", source)
		if rejected := ensureFailuresFor(r.Errors(), "shadowed") != 0; rejected != (expected != 3) {
			t.Fatalf("expected %d: %s", expected, allDiagnostics(r))
		}
	}
}

func TestSMTLocalViewLengthGuard(t *testing.T) {
	const source = `def pair(a: view[f64], b: mutable view[f64]) -> void:
    requires a.len == b.len
    pass

def sliced(values: view[f64], rows: mutable view[f64], width: usize) -> void:
    row: mutable view[f64] = rows[0:width]
    return if values.len != row.len
%s
`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"same", "    pair(values, row)", true},
		{"other", "    pair(values, rows)", false},
		{"rebound", "    row <- rows[0:1]\n    pair(values, row)", false},
		{"shadow", "    if width > 1:\n        row: mutable view[f64] = rows[0:1]\n        pair(values, row)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, "local_view.elisa", fmt.Sprintf(source, tc.body))
			if !tc.valid && !strings.Contains(strings.Join(result.Errors(), "\n"), "precondition of \"pair\"") {
				t.Fatal(result.Errors())
			}
			if (len(result.Errors()) == 0) != tc.valid {
				t.Fatal(result.Errors())
			}
		})
	}
}
