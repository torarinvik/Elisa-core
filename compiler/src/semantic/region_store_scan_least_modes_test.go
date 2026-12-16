package semantic

import (
	"math/rand"
	"testing"

	"elisacore/src/ast"
)

// storeScanModeGraph is a call graph whose nodes store own[node] themselves and, through each
// call, at most what the callee stores and the call passes.
type storeScanModeGraph struct {
	own   []storeMode
	calls [][]storeScanModeCall
}

type storeScanModeCall struct {
	callee int
	passed storeMode
}

func randomStoreScanModeGraph(random *rand.Rand) storeScanModeGraph {
	nodes := 2 + random.Intn(9)
	graph := storeScanModeGraph{own: make([]storeMode, nodes), calls: make([][]storeScanModeCall, nodes)}
	for node := range graph.own {
		if random.Intn(4) == 0 {
			graph.own[node] = storeMode(random.Intn(int(storeHeader) + 1))
		}
		for range random.Intn(4) {
			graph.calls[node] = append(graph.calls[node], storeScanModeCall{random.Intn(nodes), storeMode(1 + random.Intn(int(storeHeader)))})
		}
	}
	return graph
}

// scan is one pass over node's body with ask answering for the callees. Like a body scan it stops
// once nothing can raise the mode.
func (g storeScanModeGraph) scan(node int, ask func(int) storeMode) storeMode {
	mode := g.own[node]
	for _, call := range g.calls[node] {
		if mode == storeHeader {
			break
		}
		mode = maxStoreMode(mode, min(call.passed, ask(call.callee)))
	}
	return mode
}

// leastModes raises every mode from none until no pass changes one.
func (g storeScanModeGraph) leastModes() []storeMode {
	modes := make([]storeMode, len(g.own))
	for changed := true; changed; {
		changed = false
		for node := range modes {
			if mode := g.scan(node, func(callee int) storeMode { return modes[callee] }); mode != modes[node] {
				modes[node], changed = mode, true
			}
		}
	}
	return modes
}

func TestStoreScanFramesFindTheLeastModesInEveryOrder(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	for range 20000 {
		graph := randomStoreScanModeGraph(random)
		want := graph.leastModes()
		a := &Analyzer{}
		keys := make([]storeScanKey, len(graph.own))
		for node := range keys {
			keys[node] = storeScanKey{decl: &ast.FuncDecl{}}
		}
		open := map[int]bool{}
		var ask func(node int) storeMode
		ask = func(node int) storeMode {
			if mode, final := a.lookupStoreScanMode(keys[node]); final {
				if mode != want[node] {
					t.Fatalf("%+v: node %d is final with mode %d, want %d", graph, node, mode, want[node])
				}
				return mode
			}
			if open[node] {
				return a.storeScanOpenCycle(keys[node])
			}
			if mode, valid := a.storeScanReuseProvisional(keys[node]); valid {
				return mode
			}
			return a.storeScanSolveFrame(keys[node], func() storeMode {
				open[node] = true
				defer delete(open, node)
				return graph.scan(node, ask)
			})
		}
		for _, node := range random.Perm(len(keys)) {
			if mode := ask(node); mode != want[node] {
				t.Fatalf("%+v: node %d has mode %d, want %d", graph, node, mode, want[node])
			}
		}
	}
}
