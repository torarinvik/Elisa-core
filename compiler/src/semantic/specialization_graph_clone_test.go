package semantic

import (
	"elisacore/src/ast"
	"reflect"
	"testing"
)

func TestSpecializationGraphClone(t *testing.T) {
	if !specializationGraphCacheSchema("storeFlowSCC") || !specializationGraphCacheSchema("callEdgeCache") || specializationGraphCacheSchema("unknown") {
		t.Fatal("unexpected schema validation")
	}
	a, b, c, d := &ast.FuncDecl{Name: "a"}, &ast.FuncDecl{Name: "b"}, &ast.FuncDecl{Name: "c"}, &ast.FuncDecl{Name: "d"}
	shared := make([]*ast.FuncDecl, 1, 4)
	shared[0] = d
	for _, src := range []map[*ast.FuncDecl][]*ast.FuncDecl{nil, {}, {a: shared, b: nil, c: {}, d: shared}} {
		got := cloneSpecializationFuncDeclSliceMap(src, true)
		fallback := cloneSpecializationFuncDeclSliceMap(src, false)
		want := deepCloneValue(reflect.ValueOf(src)).Interface().(map[*ast.FuncDecl][]*ast.FuncDecl)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(fallback, want) {
			t.Fatal("clone differs from reflection")
		}
		if len(src) == 0 {
			continue
		}
		if got[b] != nil || got[c] == nil || cap(got[a]) != len(got[a]) || &got[a][0] != &src[a][0] || &got[a][0] != &got[d][0] {
			t.Fatal("slice nilness, capacity or backing changed")
		}
		row := append(got[a], a)
		if &row[0] == &src[a][0] {
			t.Fatal("append retained source backing")
		}
		delete(got, a)
		if _, ok := src[a]; !ok {
			t.Fatal("outer map was shared")
		}
	}
}

func TestSharedSpecializationGraphRows(t *testing.T) {
	source, target, unrelated := &ast.FuncDecl{}, &ast.FuncDecl{}, &ast.FuncDecl{}
	backing := []*ast.FuncDecl{target, unrelated}
	graph := specializationGraphBase{
		edges:      map[*ast.FuncDecl][]*ast.FuncDecl{source: backing[:1], unrelated: nil},
		components: map[*ast.FuncDecl][]*ast.FuncDecl{source: {source}},
	}
	worker := func() *Analyzer {
		return &Analyzer{parallel: &parallelWorkerState{imported: map[*ast.FuncDecl]bool{source: true, target: true}, specialization: &specializationContext{graph: graph}}}
	}
	first, second := worker(), worker()
	edges := first.callEdgesOf(source)
	if len(edges) != 1 || edges[0] != target || cap(edges) != 1 || len(first.callEdgeCache) != 1 {
		t.Fatal("expected only the requested, capacity-limited edge row")
	}
	if component := first.storeFlowComponent(source); len(component) != 1 || component[0] != source {
		t.Fatal("edge and component rows were mixed")
	}
	first.callEdgeCache[source] = nil
	if first.callEdgesOf(source) != nil || second.callEdgesOf(source)[0] != target {
		t.Fatal("worker-local nil override escaped its scope")
	}
	if row, found := first.cachedGraphRow(unrelated, &first.callEdgeCache, false); !found || row != nil {
		t.Fatal("cached nil edges must be distinguishable from a missing row")
	}
	if second.storeFlowSCC != nil || graph.edges[source][0] != target || backing[1] != unrelated {
		t.Fatal("worker changed the canonical graph or populated an unrelated cache")
	}
}
