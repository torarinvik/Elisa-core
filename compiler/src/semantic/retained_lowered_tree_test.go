package semantic

import (
	"elisacore/src/ast"
	"strings"
	"testing"
)

const retainedLoweredSource = `
effect Ask:
    def read() -> i64

handler static Constant(value: i64) for Ask:
    def read() -> i64:
        resume(value)

def leaf() -> i64 can[Ask]:
    return Ask.read()

module Scans:
    public:
        def first_scan(value: i64) -> i64:
            return value + 1

        def finish(value: i64) -> i64:
            return value * 2

def main() -> i64:
    can Ask with Constant(31):
        return Scans::finish(Scans::first_scan(leaf()))
`

func retainedLoweredNames(file *ast.File) string {
	var names []string
	retainedWalkBlockMembers(file.Decls, nil, func(block *ast.NamespaceDecl, member ast.Decl) {
		if fn, ok := member.(*ast.FuncDecl); ok {
			if block != nil {
				names = append(names, block.Name+"."+fn.Name)
			} else {
				names = append(names, fn.Name)
			}
		}
	})
	return strings.Join(names, " ")
}

// Effect-helper specialization gives code generation its own copy of each block. A function
// that leaves or enters the analyzed file must leave or enter that copy too: a stale member
// has no symbol to generate from, and a missing one is never emitted.
func TestRetainedUpdateKeepsLoweredTreeInStep(t *testing.T) {
	result, retained := AnalyzeRetained(retainedParse(t, retainedLoweredSource), retainedParse(t, retainedLoweredSource), []byte(retainedLoweredSource), AnalyzeOptions{})
	if retained == nil || len(result.Errors()) != 0 {
		t.Fatalf("analysis failed: %s", retainedDiagnostics(result))
	}
	lowered := retained.loweredTree()
	if lowered == nil {
		t.Fatal("the program has no lowered tree; the test needs a specialized effect helper")
	}
	functions := map[string]*ast.FuncDecl{}
	var scans *ast.NamespaceDecl
	retainedWalkBlockMembers(retained.a.file.Decls, nil, func(block *ast.NamespaceDecl, member ast.Decl) {
		if fn, ok := member.(*ast.FuncDecl); ok {
			functions[fn.Name] = fn
			if fn.Name == "finish" {
				scans = block
			}
		}
	})
	if err := lowered.accepts([]*ast.FuncDecl{functions["leaf"]}, nil); err == nil {
		t.Fatal("removing a specialized helper was accepted")
	}
	// Analysis rewrote main's own call, so the caller comes from a fresh parse.
	var caller *ast.FuncDecl
	for _, decl := range retainedParse(t, retainedLoweredSource).Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name == "main" {
			caller = fn
		}
	}
	if err := lowered.accepts(nil, []*ast.FuncDecl{caller}); err == nil {
		t.Fatal("adding a caller of a specialized helper was accepted")
	}
	removed := []*ast.FuncDecl{functions["first_scan"]}
	if err := lowered.accepts(removed, nil); err != nil {
		t.Fatal(err)
	}
	lowered.removeFunctions(removed)
	if names := retainedLoweredNames(lowered.file); strings.Contains(names, "Scans.first_scan") || !strings.Contains(names, "Scans.finish") {
		t.Fatalf("lowered tree after the removal: %s", names)
	}
	second := &ast.FuncDecl{Name: "second_scan"}
	top := &ast.FuncDecl{Name: "extra"}
	scans.Decls = append(scans.Decls, second)
	retained.a.file.Decls = append(retained.a.file.Decls, top)
	if !lowered.addFunctions(retained.a.file, []scopedDecl{{Decl: second, Namespace: "Scans"}, {Decl: top}}) {
		t.Fatal("the added functions found no lowered block")
	}
	names := " " + retainedLoweredNames(lowered.file) + " "
	if !strings.Contains(names, " Scans.second_scan ") || !strings.Contains(names, " extra ") {
		t.Fatalf("lowered tree after the additions: %s", names)
	}
}
