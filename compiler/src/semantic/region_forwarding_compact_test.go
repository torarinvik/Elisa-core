package semantic

import (
	"strings"
	"testing"

	"elisacore/src/ast"
	"elisacore/src/lexer"
	"elisacore/src/parser"
)

func forwardingFixture(t testing.TB) (*ast.FuncDecl, *ast.FuncDecl) {
	t.Helper()
	source := "def sink(value: i64):\n    pass\ndef caller(value: i64):\n" + strings.Repeat("    sink(value)\n    sink(local)\n", 128)
	l := lexer.New("forward.elisa", []byte(source))
	p := parser.New(l.Tokenize())
	file := p.ParseFile("forward.elisa")
	if len(l.Errors()) != 0 || len(p.Errors()) != 0 {
		t.Fatal("invalid forwarding fixture")
	}
	return file.Decls[0].(*ast.FuncDecl), file.Decls[1].(*ast.FuncDecl)
}

func TestRegionForwardingIgnoresLocalsAndDuplicateTargets(t *testing.T) {
	sink, caller := forwardingFixture(t)
	callers := make(map[*ast.FuncDecl][]*ast.FuncDecl)
	forwarding := collectRegionParamForwarding([]*ast.FuncDecl{caller}, map[string]*ast.FuncDecl{"sink": sink}, nil, callers)[caller]
	if dependencies := callers[sink]; len(dependencies) != 1 || dependencies[0] != caller {
		t.Fatalf("unexpected reverse dependencies: %v", dependencies)
	}
	if targets := forwarding.direct["value"]; len(targets) != 1 || targets[0].callee != sink || targets[0].argPos != 0 {
		t.Fatalf("unexpected forwarding targets: %#v", targets)
	}
	if _, ok := forwarding.direct["local"]; ok {
		t.Fatal("local name entered parameter forwarding")
	}
}

func TestRegionForwardingTracksReferencesWithoutParameters(t *testing.T) {
	sink, _ := forwardingFixture(t)
	file := retainedParse(t, "def callback():\n    consume((sink))\n")
	caller := file.Decls[0].(*ast.FuncDecl)
	callers := make(map[*ast.FuncDecl][]*ast.FuncDecl)
	collectRegionParamForwarding([]*ast.FuncDecl{caller}, map[string]*ast.FuncDecl{"sink": sink}, nil, callers)
	if dependencies := callers[sink]; len(dependencies) != 1 || dependencies[0] != caller {
		t.Fatalf("unexpected callback dependencies: %v", dependencies)
	}
}

func BenchmarkRegionForwardingRepeatedCalls(b *testing.B) {
	sink, caller := forwardingFixture(b)
	cands := []*ast.FuncDecl{caller}
	byName := map[string]*ast.FuncDecl{"sink": sink}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		collectRegionParamForwarding(cands, byName, nil, make(map[*ast.FuncDecl][]*ast.FuncDecl))
	}
}

func TestRegionForwardingGrowthPrefilterMatchesBodyWalk(t *testing.T) {
	file := retainedParse(t, `def grow(first: mutable darray[i64]&, second: mutable darray[i64]&, untouched: mutable darray[i64]&):
    if true:
        first.push(1)
    in perm:
        second.extend([2, 3])
`)
	fn := file.Decls[0].(*ast.FuncDecl)
	forwarding := collectRegionParamForwarding([]*ast.FuncDecl{fn}, nil, nil, nil)[fn]
	for i := range fn.Params {
		param := &fn.Params[i]
		if got, want := forwarding.grownContainers[param.Name], paramContainerIsGrown(fn.Body, param); got != want {
			t.Errorf("growth prefilter for %s: got %v, want %v", param.Name, got, want)
		}
	}
}

func TestRegionForwardingPrefersSiblingOverUnrelatedBareName(t *testing.T) {
	sibling, caller := forwardingFixture(t)
	unrelated, _ := forwardingFixture(t)
	names := map[string]*ast.FuncDecl{"sink": unrelated, "First.sink": sibling, "Second.sink": unrelated}
	scopes := map[*ast.FuncDecl]scopedDecl{caller: {Namespace: "First"}}
	callers := make(map[*ast.FuncDecl][]*ast.FuncDecl)
	forwarding := collectRegionParamForwarding([]*ast.FuncDecl{caller}, names, scopes, callers)[caller]
	if targets := forwarding.direct["value"]; len(targets) != 1 || targets[0].callee != sibling {
		t.Fatalf("expected sibling forwarding, got %v", targets)
	}
	if len(callers[unrelated]) != 0 || len(callers[sibling]) != 1 || callers[sibling][0] != caller {
		t.Fatalf("unexpected reverse dependencies: %v", callers)
	}
}
