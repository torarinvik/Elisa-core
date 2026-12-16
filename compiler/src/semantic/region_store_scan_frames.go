package semantic

import (
	"math/bits"

	"elisacore/src/ast"
)

// Store-scan DFS frames. calleeStoreModeIntoSeen / calleeReturnModeOf search callee summaries
// depth first. The summaries of a call cycle depend on each other, and a body's mode only ever
// grows with its callees' modes, so the one right answer is the LEAST fixpoint of the cycle: a
// store is reported exactly when some finite chain of calls performs it. That answer belongs to
// the declaration, not to the query, so it must not depend on which member is asked first.
//
// A key already on the search STACK answers its current lower bound (`none` at first). When the
// frame closes with more than the bound it handed out, the bound is raised and the body is
// scanned again; a bound only grows, so this ends. No caller may treat an answer given inside an
// open cycle as more than a bound: the frame that owns the bound repeats everything that read it.
//
// A result is final -- cacheable for good -- when its search consulted no frame above it on the
// stack. Otherwise it is provisional: valid only while the deepest such frame's current pass is
// still running, and it may be reused only then. When that frame settles, the results of its last
// pass agree with its answer, so from then on they rest on the frames its own answer rests on. Reading a finished-but-provisional key as `none`
// (a visited set instead of a stack) dropped the stores of a sibling path.

// storeScanDepths is a set of stack depths.
type storeScanDepths []uint64

func (d *storeScanDepths) add(depth int) {
	for len(*d) <= depth/64 {
		*d = append(*d, 0)
	}
	(*d)[depth/64] |= 1 << (depth % 64)
}

func (d storeScanDepths) has(depth int) bool {
	return depth/64 < len(d) && d[depth/64]&(1<<(depth%64)) != 0
}

// deepest returns the largest depth of the set, or -1.
func (d storeScanDepths) deepest() int {
	for i := len(d) - 1; i >= 0; i-- {
		if d[i] != 0 {
			return i*64 + bits.Len64(d[i]) - 1
		}
	}
	return -1
}

// addAll adds the depths of other.
func (d *storeScanDepths) addAll(other storeScanDepths) {
	for len(*d) < len(other) {
		*d = append(*d, 0)
	}
	for i, word := range other {
		(*d)[i] |= word
	}
}

// below copies the depths smaller than limit.
func (d storeScanDepths) below(limit int) storeScanDepths {
	result := append(storeScanDepths(nil), d[:min(len(d), limit/64+1)]...)
	if limit/64 < len(result) {
		result[limit/64] &= 1<<(limit%64) - 1
	}
	return result
}

type storeScanFrame struct {
	// id names the running pass over the frame's body; every repeat gets a new one.
	id uint64
	// deps: the frames, this one included, whose bound the running pass consulted.
	deps storeScanDepths
	// resting: the provisional results whose deepest open dependency is this frame.
	resting []storeScanKey
}

type storeScanProvisional struct {
	mode storeMode
	deps storeScanDepths
	// id of the pass of the deepest frame in deps.
	id uint64
}

// storeScanConsult records that the running pass read the bounds of the open frames in deps.
func (a *Analyzer) storeScanConsult(deps storeScanDepths) {
	a.storeScanCycleHit = true
	if n := len(a.storeScanFrames); n > 0 {
		a.storeScanFrames[n-1].deps.addAll(deps.below(n))
	}
}

// storeScanOpenCycle answers a key that is on the search stack with its current lower bound.
func (a *Analyzer) storeScanOpenCycle(key storeScanKey) storeMode {
	// An unknown depth reads as the outermost frame: never final early.
	var deps storeScanDepths
	deps.add(a.storeScanFrameAt[key])
	a.storeScanConsult(deps)
	return a.storeScanBounds[key]
}

// storeScanReuseProvisional returns a provisional result whose open dependencies still stand.
func (a *Analyzer) storeScanReuseProvisional(key storeScanKey) (storeMode, bool) {
	p, ok := a.storeScanProvisionalMemo[key]
	if !ok {
		return storeNone, false
	}
	if depth := p.deps.deepest(); depth >= len(a.storeScanFrames) || a.storeScanFrames[depth].id != p.id {
		return storeNone, false
	}
	a.storeScanConsult(p.deps)
	return p.mode, true
}

// storeScanSolveFrame opens key's frame, scans its body to the least fixpoint under the bounds
// of the frames above it, and memoizes the result as final or provisional.
func (a *Analyzer) storeScanSolveFrame(key storeScanKey, scan func() storeMode) storeMode {
	depth := len(a.storeScanFrames)
	if depth == 0 || a.storeScanFrameAt == nil {
		a.storeScanFrameAt = map[storeScanKey]int{}
		a.storeScanBounds = map[storeScanKey]storeMode{}
	}
	saved := a.storeScanCycleHit
	a.storeScanCycleHit = false
	a.storeScanFrameAt[key] = depth
	a.storeScanFrames = append(a.storeScanFrames, storeScanFrame{})
	var mode storeMode
	for {
		a.storeScanFrameSeq++
		a.storeScanFrames[depth] = storeScanFrame{id: a.storeScanFrameSeq}
		mode = maxStoreMode(scan(), a.storeScanBounds[key])
		if mode == a.storeScanBounds[key] || !a.storeScanFrames[depth].deps.has(depth) {
			break
		}
		a.storeScanBounds[key] = mode
	}
	frame := a.storeScanFrames[depth]
	// The last pass may find more than the bound without reading it: a body it calls read the
	// bound in a pass of its own that was then repeated. The results resting on this frame
	// assumed the refuted bound, so they are dropped and found anew when asked for.
	if mode != a.storeScanBounds[key] {
		frame.resting = nil
	}
	above := frame.deps.below(depth)
	a.storeScanFrames = a.storeScanFrames[:depth]
	delete(a.storeScanFrameAt, key)
	if above.deepest() >= 0 {
		a.storeScanRest(key, mode, above)
		for _, member := range frame.resting {
			if p := a.storeScanProvisionalMemo[member]; p.id == frame.id {
				deps := p.deps.below(depth)
				deps.addAll(above)
				a.storeScanRest(member, p.mode, deps)
			}
		}
		a.storeScanConsult(above)
		return mode
	}
	a.cacheStoreScan(key, mode)
	if !a.storeScanSpecializationTargetHit() {
		for _, member := range frame.resting {
			if p := a.storeScanProvisionalMemo[member]; p.id == frame.id {
				a.cacheStoreScan(member, p.mode)
			}
		}
	}
	if depth == 0 {
		clear(a.storeScanProvisionalMemo)
	}
	a.storeScanCycleHit = saved
	return mode
}

// storeScanRest memoizes a provisional result, valid while the running pass of the deepest frame
// in deps lasts.
func (a *Analyzer) storeScanRest(key storeScanKey, mode storeMode, deps storeScanDepths) {
	if a.storeScanProvisionalMemo == nil {
		a.storeScanProvisionalMemo = map[storeScanKey]storeScanProvisional{}
	}
	frame := &a.storeScanFrames[deps.deepest()]
	a.storeScanProvisionalMemo[key] = storeScanProvisional{mode: mode, deps: deps, id: frame.id}
	frame.resting = append(frame.resting, key)
}

// storeScanSpecializationTargetHit: the running search read the body a generic specialization is
// being analyzed for, whose modes must not be taken for another instance's.
func (a *Analyzer) storeScanSpecializationTargetHit() bool {
	return a.parallel != nil && a.parallel.specialization != nil && a.parallel.specialization.storeScanTargetHit
}

// storeScanBeginSearch starts an independent top-level search (a fresh `seen`): frames of an
// enclosing search are not cycles of this one.
func (a *Analyzer) storeScanBeginSearch() func() {
	frames, at, bounds := a.storeScanFrames, a.storeScanFrameAt, a.storeScanBounds
	a.storeScanFrames, a.storeScanFrameAt, a.storeScanBounds = nil, nil, nil
	return func() { a.storeScanFrames, a.storeScanFrameAt, a.storeScanBounds = frames, at, bounds }
}

// storeScanSummaryNeverReaches: decl's completed store-flow summary has no edge from parameter
// other into parameter index. A summary still being solved (an assumption) proves nothing.
func (a *Analyzer) storeScanSummaryNeverReaches(decl *ast.FuncDecl, other, index int) bool {
	decl = a.storeScanDecl(decl)
	if decl == nil || funcHasArenaParam(decl) || a.storeFlowInProgress[decl] != nil || a.storeFlowActive[decl] {
		return false
	}
	summary := a.storeFlowSummaryFor(decl)
	return summary != nil && a.storeFlowSummaries[decl] == summary && !summary.reaches(other, index)
}
