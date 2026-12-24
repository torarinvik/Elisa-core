package semantic

import (
	"elisacore/src/ast"
	"fmt"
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

// retainedLoweredOutline lists the declarations of a tree in order, with their kinds and places.
func retainedLoweredOutline(file *ast.File) string {
	var outline []string
	retainedWalkBlockMembers(file.Decls, nil, func(block *ast.NamespaceDecl, member ast.Decl) {
		name := ""
		switch n := member.(type) {
		case *ast.FuncDecl:
			name = n.Name
		case *ast.NamespaceDecl:
			name = n.Name
		case *ast.ConstDecl:
			name = n.Name
		case *ast.GlobalDecl:
			name = n.Name
		case *ast.StructDecl:
			name = fmt.Sprintf("%s of %d fields", n.Name, len(n.Fields))
		}
		if block != nil {
			name = block.Name + "." + name
		}
		outline = append(outline, fmt.Sprintf("%d: %T %s", member.Pos().Line, member, name))
	})
	return strings.Join(outline, "\n")
}

func loweredFunctions(retained *RetainedAnalysis) map[string]*ast.FuncDecl {
	functions := map[string]*ast.FuncDecl{}
	retainedWalkBlockMembers(retained.a.file.Decls, nil, func(_ *ast.NamespaceDecl, member ast.Decl) {
		if fn, ok := member.(*ast.FuncDecl); ok {
			functions[fn.Name] = fn
		}
	})
	return functions
}

// A caller of a specialized helper is bound to a specialization when it is lowered, so neither
// can come or go in place.
func TestRetainedLoweredTreeRefusesSpecializedFunctions(t *testing.T) {
	result, retained := AnalyzeRetained(retainedParse(t, retainedLoweredSource), retainedParse(t, retainedLoweredSource), []byte(retainedLoweredSource), AnalyzeOptions{})
	if retained == nil || len(result.Errors()) != 0 {
		t.Fatalf("analysis failed: %s", retainedDiagnostics(result))
	}
	lowered := retained.loweredTree()
	if lowered == nil || lowered.open {
		t.Fatal("the test needs a program with a specialized effect helper whose place is certain")
	}
	if err := lowered.accepts([]*ast.FuncDecl{loweredFunctions(retained)["leaf"]}, nil); err == nil {
		t.Fatal("removing a specialized helper was accepted")
	}
	// Analysis rewrote main's own call, so the caller comes from a fresh parse.
	for _, decl := range retainedParse(t, retainedLoweredSource).Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name == "main" && lowered.accepts(nil, []*ast.FuncDecl{fn}) == nil {
			t.Fatal("adding a caller of a specialized helper was accepted")
		}
	}
}

// Effect-helper specialization gives code generation its own copy of each block, and code
// generation emits what it lists, in that order. After an update the lowered tree must list
// what that of a fresh analysis lists.
func TestRetainedUpdateKeepsLoweredTreeInStep(t *testing.T) {
	insert := func(source, before, text string) string {
		if !strings.Contains(source, before) {
			t.Fatalf("no %q to insert before", before)
		}
		return strings.Replace(source, before, text+before, 1)
	}
	plain := retainedLoweredSource
	early := insert(plain, "\neffect Ask", "\ndef early(value: i64) -> i64:\n    return value\n")
	around := insert(insert(early, "def leaf()", "def before_leaf() -> i64:\n    return 1\n\n"), "module Scans", "def after_leaf() -> i64:\n    return 2\n\n")
	inside := insert(around, "        def finish", "        def second_scan(value: i64) -> i64:\n            return value + 2\n\n")
	removed := strings.Replace(inside, "        def first_scan(value: i64) -> i64:\n            return value + 1\n\n", "", 1)
	removed = strings.Replace(removed, "Scans::first_scan(leaf())", "Scans::second_scan(leaf())", 1)
	header := strings.Replace(removed, "def finish(value: i64) -> i64:", "def finish(value: i64, more: i64 = 1) -> i64:", 1)
	values := insert(header, "module Scans", "const LIMIT: i64 = 3\n\nglobal counted: i64 = 0\n\nstruct Pair:\n    left: i64\n\n")
	fields := strings.Replace(values, "    left: i64\n", "    left: i64\n    right: i64\n", 1)
	last := fields + "\ndef late() -> i64:\n    return 9\n"
	_, retained := AnalyzeRetained(retainedParse(t, plain), retainedParse(t, plain), []byte(plain), AnalyzeOptions{})
	for step, source := range []string{early, around, inside, removed, header, values, fields, last, plain} {
		updated, err := retained.Update(retainedParse(t, source), retainedParse(t, source), []byte(source))
		if err != nil {
			t.Fatalf("step %d fell back: %v", step, err)
		}
		fresh := AnalyzeWithOptions(retainedParse(t, source), AnalyzeOptions{})
		if len(fresh.Errors()) != 0 {
			t.Fatalf("step %d: %v", step, fresh.Errors())
		}
		if got, want := retainedLoweredOutline(updated.LoweredFile), retainedLoweredOutline(fresh.LoweredFile); got != want {
			t.Fatalf("step %d lists\n%s\na fresh analysis lists\n%s", step, got, want)
		}
	}
}
