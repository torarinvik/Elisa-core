package semantic

import (
	"elisacore/src/ast"
	"reflect"
	"sync"
)

// Clone the outer map while preserving the reflective clone's restricted slice
// capacities and shared backing arrays. A caller cannot append into the source.
var specializationGraphCacheSchemas = sync.OnceValue(func() map[string]bool {
	result := make(map[string]bool, 2)
	for _, name := range []string{"storeFlowSCC", "callEdgeCache"} {
		field, ok := reflect.TypeFor[Analyzer]().FieldByName(name)
		result[name] = ok && field.Type == reflect.TypeFor[map[*ast.FuncDecl][]*ast.FuncDecl]()
	}
	return result
})

func specializationGraphCacheSchema(name string) bool {
	return specializationGraphCacheSchemas()[name]
}

func cloneSpecializationFuncDeclSliceMap(src map[*ast.FuncDecl][]*ast.FuncDecl, allowed bool) map[*ast.FuncDecl][]*ast.FuncDecl {
	if !allowed {
		return deepCloneValue(reflect.ValueOf(src)).Interface().(map[*ast.FuncDecl][]*ast.FuncDecl)
	}
	if src == nil {
		return nil
	}
	dst := make(map[*ast.FuncDecl][]*ast.FuncDecl, len(src))
	for decl, row := range src {
		if row != nil {
			row = row[:len(row):len(row)]
		}
		dst[decl] = row
	}
	return dst
}

// Shared codegen freezes these canonical tables for the worker lifetime.
// A row copied on first access has the same append isolation as a cloned row.
type specializationGraphBase struct {
	fillMayAdopt map[*ast.FuncDecl]bool
	edges        map[*ast.FuncDecl][]*ast.FuncDecl
	components   map[*ast.FuncDecl][]*ast.FuncDecl
}

func (a *Analyzer) cachedGraphRow(decl *ast.FuncDecl, local *map[*ast.FuncDecl][]*ast.FuncDecl, component bool) ([]*ast.FuncDecl, bool) {
	if row, ok := (*local)[decl]; ok {
		return row, true
	}
	if a.parallel == nil || a.parallel.specialization == nil {
		return nil, false
	}
	graph := &a.parallel.specialization.graph
	base := graph.edges
	if component {
		base = graph.components
	}
	row, ok := base[decl]
	if ok {
		if *local == nil {
			*local = make(map[*ast.FuncDecl][]*ast.FuncDecl)
		}
		row = row[:len(row):len(row)]
		(*local)[decl] = row
	}
	return row, ok
}
