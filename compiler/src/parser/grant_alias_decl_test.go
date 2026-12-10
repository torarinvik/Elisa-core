package parser

import (
	"testing"

	"elisacore/src/ast"
)

// `grant Name = ref, ref` parses into a AliasDecl with its permission refs.
func TestParseAliasDecl(t *testing.T) {
	file, errs := parseSourceFile(t, `
alias HostSeg = Segment.Host, Unsafe.SegmentMutation
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	decl, ok := file.Decls[0].(*ast.AliasDecl)
	if !ok {
		t.Fatalf("expected AliasDecl, got %T", file.Decls[0])
	}
	if decl.Name != "HostSeg" {
		t.Fatalf("expected name HostSeg, got %q", decl.Name)
	}
	if len(decl.Refs) != 2 {
		t.Fatalf("expected 2 refs, got %d: %#v", len(decl.Refs), decl.Refs)
	}
	if decl.Refs[0].Name != "Segment" || decl.Refs[0].Member != "Host" {
		t.Fatalf("expected Segment.Host, got %q.%q", decl.Refs[0].Name, decl.Refs[0].Member)
	}
	if decl.Refs[1].Name != "Unsafe" || decl.Refs[1].Member != "SegmentMutation" {
		t.Fatalf("expected Unsafe.SegmentMutation, got %q.%q", decl.Refs[1].Name, decl.Refs[1].Member)
	}
}

// `alias Name = Type` parses as one bare ref, also inside a module; the analyzer decides that
// the ref names a type.
func TestParseAliasDeclWithSingleTypeName(t *testing.T) {
	file, errs := parseSourceFile(t, `
module Units:
    alias Word = i32
`)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	module, ok := file.Decls[0].(*ast.NamespaceDecl)
	if !ok || len(module.Decls) != 1 {
		t.Fatalf("expected a module with one declaration, got %#v", file.Decls[0])
	}
	decl, ok := module.Decls[0].(*ast.AliasDecl)
	if !ok {
		t.Fatalf("expected AliasDecl, got %T", module.Decls[0])
	}
	if decl.Name != "Word" || len(decl.Refs) != 1 || decl.Refs[0].Name != "i32" || decl.Refs[0].Member != "" {
		t.Fatalf("expected Word = i32, got %#v", decl)
	}
}
