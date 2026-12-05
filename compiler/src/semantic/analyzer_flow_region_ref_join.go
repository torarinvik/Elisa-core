package semantic

// View provenance at control-flow joins.
//
// currentRegionRefs records, per local, the regions whose storage the local's
// value may point into. A branch or loop body is analyzed against a private copy
// of that map, so an assignment made on one path (`local <- inner.as_sview()`
// inside an `if` arm or a loop body) must flow back out at the join. The joined
// state is a may-dependency: a local depends on every region it depends on along
// any path that reaches the join, so a later store into a longer-lived region is
// checked against the shortest-lived of them.

// joinRegionRefPaths returns the union of the provenance maps of every path that
// reaches a join. Each path map is read-only; the result is a fresh map.
func joinRegionRefPaths(paths []map[*Symbol]regionRefState) map[*Symbol]regionRefState {
	joined := map[*Symbol]regionRefState{}
	statesBySymbol := map[*Symbol][]regionRefState{}
	for _, path := range paths {
		for sym, state := range path {
			statesBySymbol[sym] = append(statesBySymbol[sym], state)
		}
	}
	for sym, states := range statesBySymbol {
		if merged, ok := mergeRegionRefStates(states...); ok {
			joined[sym] = merged
		}
	}
	return joined
}

// joinCurrentRegionRefs installs the join of the given paths as the current
// provenance state. With no path reaching the join (every arm left the block),
// the current state is kept: code after the join is unreachable.
func (a *Analyzer) joinCurrentRegionRefs(paths []map[*Symbol]regionRefState) {
	if len(paths) == 0 || a.currentRegionRefs == nil {
		return
	}
	a.currentRegionRefs = joinRegionRefPaths(paths)
	a.currentRegionRefsBorrowed = false
}

// joinLoopRegionRefs joins a loop's entry state with its body's end state: the
// body may run zero times or any number of times before the loop exits.
func (a *Analyzer) joinLoopRegionRefs(body map[*Symbol]regionRefState) {
	if body == nil {
		return
	}
	a.joinCurrentRegionRefs([]map[*Symbol]regionRefState{a.currentRegionRefs, body})
}
