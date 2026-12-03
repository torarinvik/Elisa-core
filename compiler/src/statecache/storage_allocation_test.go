package statecache

import (
	"reflect"
	"runtime"
	"testing"
)

type storageAllocationNode struct {
	Names  map[string]int
	Shared map[int]*storageAllocationNode
	Next   *storageAllocationNode
	Values []int
}

type storageAllocationGraph struct {
	Nodes  []*storageAllocationNode
	Index  map[int]*storageAllocationNode
	Counts map[string]map[int]bool
}

func buildStorageAllocationGraph(count int) *storageAllocationGraph {
	root := &storageAllocationGraph{Index: map[int]*storageAllocationNode{}, Counts: map[string]map[int]bool{}}
	for i := 0; i < count; i++ {
		node := &storageAllocationNode{Names: map[string]int{"own": i}, Values: make([]int, i%4, 4)}
		for j := range node.Values {
			node.Values[j] = i + j
		}
		if i%7 == 0 {
			node.Names = nil
		}
		if i != 0 {
			// Halving keeps the chain of Next pointers shallow.
			node.Next = root.Nodes[i/2]
			// Every node shares the first node's map, so its identity must survive.
			node.Shared = root.Nodes[0].Shared
		} else {
			node.Shared = map[int]*storageAllocationNode{}
		}
		root.Nodes = append(root.Nodes, node)
		if i%5 == 0 {
			root.Index[i] = node
		}
	}
	root.Nodes[0].Shared[1] = root.Nodes[count-1]
	root.Counts["even"] = map[int]bool{0: true, 2: true}
	root.Counts["empty"] = map[int]bool{}
	return root
}

// A large graph restored in parallel allocates its pointers, slices and maps
// side by side. The result must equal a serial restore, and shared maps must
// stay one map.
func TestParallelStorageAllocationRestoresEveryKind(t *testing.T) {
	const count = 30000
	root := buildStorageAllocationGraph(count)
	types := []reflect.Type{reflect.TypeFor[storageAllocationGraph]()}
	serial := New(types, nil, nil)
	parallel := New(types, nil, nil)
	parallel.EnableParallelDecode()
	for _, registry := range []*Registry{serial, parallel} {
		data, err := registry.Encode(root)
		if err != nil {
			t.Fatal(err)
		}
		for round := 0; round < 2; round++ {
			decoded, err := registry.Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			got := decoded.(*storageAllocationGraph)
			runtime.GC()
			if !reflect.DeepEqual(root, got) {
				t.Fatal("restored graph differs from the encoded one")
			}
			if got.Nodes[7].Names != nil || got.Counts["empty"] == nil {
				t.Fatal("nil and empty maps were confused")
			}
			if len(got.Nodes[3].Values) != 3 || cap(got.Nodes[3].Values) != 4 {
				t.Fatal("slice bounds changed")
			}
			got.Nodes[0].Shared[2] = got.Nodes[5]
			if got.Nodes[count-1].Shared[2] != got.Nodes[5] || got.Index[5] != got.Nodes[5] {
				t.Fatal("a shared map or pointer lost its identity")
			}
		}
	}
}

// The deferred maps are split between workers; every share must be created.
func TestDeferredMapsAreAllCreatedForAnyCount(t *testing.T) {
	types := []reflect.Type{reflect.TypeFor[storageAllocationGraph]()}
	registry := New(types, nil, nil)
	registry.EnableParallelDecode()
	for _, count := range []int{4096, 4097, 4099, 5001} {
		root := buildStorageAllocationGraph(count)
		data, err := registry.Encode(root)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := registry.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(root, decoded.(*storageAllocationGraph)) {
			t.Fatalf("graph of %d nodes changed", count)
		}
	}
}
