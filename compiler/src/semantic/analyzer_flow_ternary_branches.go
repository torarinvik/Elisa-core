package semantic

import (
	"maps"

	"elisacore/src/ast"
)

// A value-position conditional whose branches are blocks runs statements before its tail:
//
//	chosen: Token =
//	    if flag:
//	        raised: Token = bump(move token)
//	        move raised
//	    else:
//	        move token
//
// The analysis of the conditional joins its two branches, so afterwards `token`, which only the
// first branch consumed among its statements, is live again, and `raised`, which only the first
// branch declared, is live on both paths. The tails are moved into the destination after that
// join (consumeAffineTernaryBranches). Each tail must move from its own branch's state, or the
// join reports `token` and `raised` as never consumed. recordTernaryBranchChanges keeps what
// each branch changed, and ternaryBranchStart rebuilds a branch's state from the join. The arms
// of a value-position `match` move their tails the same way (analyzer_flow_match_arm_tails.go).

// affineStateChanges holds the affine states one path's statements left different from the
// state before them, and the earlier states of those values; a value the path declared has
// no earlier state.
type affineStateChanges struct {
	changed map[affineValueKey]affineValueState
	entry   map[affineValueKey]affineValueState
}

// affineStatesDiffer reports whether two states of one value differ in what the flow checks
// read: whether it is consumed, live, uninitialized or scheduled for a deferred consumption.
func affineStatesDiffer(left, right affineValueState) bool {
	return left.ConsumedBy != right.ConsumedBy ||
		(left.LiveProtocolType == nil) != (right.LiveProtocolType == nil) ||
		left.LiveProtocolDescription != right.LiveProtocolDescription ||
		left.Uninitialized != right.Uninitialized ||
		left.ScheduledForDefer != right.ScheduledForDefer
}

// affineChangesSince is what a path that started in the state `entry` and ended in `after`
// changed.
func affineChangesSince(entry, after map[affineValueKey]affineValueState) affineStateChanges {
	changes := affineStateChanges{changed: map[affineValueKey]affineValueState{}, entry: map[affineValueKey]affineValueState{}}
	for key, state := range after {
		before, existed := entry[key]
		if existed && !affineStatesDiffer(before, state) {
			continue
		}
		changes.changed[key] = state
		if existed {
			changes.entry[key] = before
		}
	}
	return changes
}

// affinePathStart is the state one of several joined paths moves its tail from: `joined` with
// the path's own changes put back, and each value only another path changed returned to its
// earlier state, or dropped when that path declared it.
func affinePathStart(joined map[affineValueKey]affineValueState, own affineStateChanges, others []affineStateChanges) map[affineValueKey]affineValueState {
	start := maps.Clone(joined)
	if start == nil {
		start = map[affineValueKey]affineValueState{}
	}
	for key, state := range own.changed {
		start[key] = state
	}
	for _, other := range others {
		for key := range other.changed {
			if _, mine := own.changed[key]; mine {
				continue
			}
			if before, existed := other.entry[key]; existed {
				start[key] = before
			} else {
				delete(start, key)
			}
		}
	}
	return start
}

// recordTernaryBranchChanges records what each branch of `n` did, compared with `entry`, the
// state before the conditional.
func (a *Analyzer) recordTernaryBranchChanges(n *ast.TernaryExpr, entry, left, right map[affineValueKey]affineValueState) {
	if a.ternaryBranchAffine == nil {
		a.ternaryBranchAffine = map[*ast.TernaryExpr][2]affineStateChanges{}
	}
	a.ternaryBranchAffine[n] = [2]affineStateChanges{affineChangesSince(entry, left), affineChangesSince(entry, right)}
}

// ternaryBranchStart is the state branch `index` of `n` (0 before `else`, 1 after) moves its
// tail from.
func (a *Analyzer) ternaryBranchStart(n *ast.TernaryExpr, index int, joined map[affineValueKey]affineValueState) map[affineValueKey]affineValueState {
	changes, recorded := a.ternaryBranchAffine[n]
	if !recorded {
		return maps.Clone(joined)
	}
	return affinePathStart(joined, changes[index], []affineStateChanges{changes[1-index]})
}
