package parser

import (
	"testing"

	"elisacore/src/ast"
)

// Phase 4: `can <set> as <Family>:` parses into CanStmt.As.
func TestParseCanCastHeader(t *testing.T) {
	src := `def build() -> i64:
    can Disk.Read as IO:
        return 0
`
	file, errs := parseSourceFile(t, src)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok {
		t.Fatalf("expected func decl, got %T", file.Decls[0])
	}
	canStmt, ok := fn.Body[0].(*ast.CanStmt)
	if !ok {
		t.Fatalf("expected can stmt, got %T", fn.Body[0])
	}
	if canStmt.As != "IO" {
		t.Fatalf("expected cast target IO, got %q", canStmt.As)
	}
	if len(canStmt.Permissions) != 1 || canStmt.Permissions[0].Name != "Disk" || canStmt.Permissions[0].Member != "Read" {
		t.Fatalf("expected Disk.Read permission, got %#v", canStmt.Permissions)
	}
}

// A plain `can <set>:` header still parses with no cast target.
func TestParsePlainCanHeaderHasNoCastTarget(t *testing.T) {
	src := `def build() -> i64:
    can Disk.Read:
        return 0
`
	file, errs := parseSourceFile(t, src)
	if len(errs) != 0 {
		t.Fatalf("unexpected parser errors: %v", errs)
	}
	fn := file.Decls[0].(*ast.FuncDecl)
	canStmt := fn.Body[0].(*ast.CanStmt)
	if canStmt.As != "" {
		t.Fatalf("expected no cast target, got %q", canStmt.As)
	}
}

func TestParseQualifiedCanCastTarget(t *testing.T) {
	for _, target := range []string{"Outer::Inner::Access", "Outer.Inner.Access"} {
		file, errs := parseSourceFile(t, "def read() -> void:\n    can Disk.Read as "+target+":\n        pass\n")
		if len(errs) != 0 {
			t.Fatalf("%s: %v", target, errs)
		}
		stmt := file.Decls[0].(*ast.FuncDecl).Body[0].(*ast.CanStmt)
		if stmt.As != "Outer.Inner.Access" {
			t.Fatalf("%s resolved to %q", target, stmt.As)
		}
	}
}
