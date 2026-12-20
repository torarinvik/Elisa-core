package parser

import (
	"reflect"
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

const enumValueConversionSource = `const enum Kind of u8:
    Low = 1
    High = 4

module Left:
    def first(raw: u8) -> bool:
        return Kind.from_value(raw) is first_kind

    def second(raw: u8) -> bool:
        return Kind.from_value(raw) is second_kind

module Right:
    def only(raw: u8) -> bool:
        return Kind.from_value(raw) is only_kind

def outside(other: Other) -> i64:
    return other.from_value(1)
`

func conversionNames(decls []ast.Decl) []string {
	var names []string
	for _, decl := range decls {
		if function, ok := decl.(*ast.FuncDecl); ok && strings.HasSuffix(function.Name, "__from_value") {
			names = append(names, function.Name)
		}
	}
	return names
}

func TestEnumValueConversionIsSynthesizedOncePerModule(t *testing.T) {
	file, errs := parseSourceFile(t, enumValueConversionSource)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if names := conversionNames(file.Decls); len(names) != 0 {
		t.Fatalf("file scope has conversions %v; no call there names one", names)
	}
	for _, decl := range file.Decls {
		switch typed := decl.(type) {
		case *ast.NamespaceDecl:
			if names := conversionNames(typed.Decls); !reflect.DeepEqual(names, []string{"Kind__from_value"}) {
				t.Fatalf("module %s has conversions %v, want one", typed.Name, names)
			}
		case *ast.FuncDecl:
			if typed.Name != "outside" {
				continue
			}
			// `other` is no const enum, so its `from_value` is an ordinary method call.
			call := typed.Body[0].(*ast.ReturnStmt).Value.(*ast.CallExpr)
			if field, ok := call.Func.(*ast.FieldExpr); !ok || field.Field != "from_value" {
				t.Fatalf("a call on a value that is no enum was rewritten to %#v", call.Func)
			}
		}
	}
}

func TestEnumValueConversionSurvivesPrefixReplay(t *testing.T) {
	source := "const enum Kind of u8:\n    Low = 1\n\ndef first(raw: u8) -> bool:\n    return Kind.from_value(raw) is first_kind\n\n" +
		"def last(raw: u8) -> i64:\n    return 2 if Kind.from_value(raw) is last_kind else 0\n"
	old := lexer.TokenizeSource("trace.elisa", []byte(source), nil)
	p := NewWithSyntaxTrace(old.CopyTokens())
	file := p.ParseFile("trace.elisa")
	if len(p.Errors()) > 0 {
		t.Fatalf("bad fixture %v", p.Errors())
	}
	snapshot, err := ast.NewSyntaxSnapshot(file, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(source, "return 2", "return 2 + 3", 1)
	tokens := lexer.New("trace.elisa", []byte(changed)).Tokenize()
	trace := p.SyntaxTrace()
	cp, ok := trace.ReusablePrefix(old.MatchingTokenPrefix(tokens), len(tokens))
	if !ok || cp.Declarations() < 2 {
		t.Fatalf("no reuse of the enum and its conversion; trace=%#v", trace)
	}
	prefixFile, err := snapshot.CopyPrefix(cp.Declarations())
	if err != nil {
		t.Fatal(err)
	}
	warm := NewWithSyntaxTrace(tokens)
	got := warm.ParseFileFromPrefix("trace.elisa", prefixFile, trace, cp)
	cold := New(lexer.New("trace.elisa", []byte(changed)).Tokenize())
	want := cold.ParseFile("trace.elisa")
	if !sameSyntaxFiles(got, want) || !reflect.DeepEqual(warm.constEnums, cold.constEnums) || !reflect.DeepEqual(warm.valueConversions, cold.valueConversions) {
		t.Fatalf("replayed parse differs from cold: conversions %v, want %v", conversionNames(got.Decls), conversionNames(want.Decls))
	}
	if names := conversionNames(want.Decls); len(names) != 1 {
		t.Fatalf("cold parse has conversions %v, want one", names)
	}
}
