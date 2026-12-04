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
// join reports `token` and `raised` as never consumed. ternaryBranchChanges keeps what each
// branch changed, and ternaryBranchStart rebuilds a branch's state from the join.

// ternaryBranchChanges holds, for each branch of one conditional, the affine states its
// statements left different from the entry, and the entry states of those values.
type ternaryBranchChanges struct {
	branch [2]map[affineValueKey]affineValueState
	entry  map[affineValueKey]affineValueState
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

// recordTernaryBranchChanges records what each branch of `n` did, compared with `entry`, the
// state before the conditional.
func (a *Analyzer) recordTernaryBranchChanges(n *ast.TernaryExpr, entry, left, right map[affineValueKey]affineValueState) {
	changes := ternaryBranchChanges{entry: map[affineValueKey]affineValueState{}}
	for index, branch := range [2]map[affineValueKey]affineValueState{left, right} {
		changes.branch[index] = map[affineValueKey]affineValueState{}
		for key, state := range branch {
			before, existed := entry[key]
			if existed && !affineStatesDiffer(before, state) {
				continue
			}
			changes.branch[index][key] = state
			if existed {
				changes.entry[key] = before
			}
		}
	}
	if a.ternaryBranchAffine == nil {
		a.ternaryBranchAffine = map[*ast.TernaryExpr]ternaryBranchChanges{}
	}
	a.ternaryBranchAffine[n] = changes
}

// ternaryBranchStart is the state branch `index` of `n` (0 before `else`, 1 after) moves its
// tail from: `joined` with the branch's own changes put back, and each value only the other
// branch changed returned to its entry state, or dropped when the other branch declared it.
func (a *Analyzer) ternaryBranchStart(n *ast.TernaryExpr, index int, joined map[affineValueKey]affineValueState) map[affineValueKey]affineValueState {
	start := maps.Clone(joined)
	changes, recorded := a.ternaryBranchAffine[n]
	if !recorded {
		return start
	}
	if start == nil {
		start = map[affineValueKey]affineValueState{}
	}
	for key, state := range changes.branch[index] {
		start[key] = state
	}
	for key := range changes.branch[1-index] {
		if _, own := changes.branch[index][key]; own {
			continue
		}
		if before, existed := changes.entry[key]; existed {
			start[key] = before
		} else {
			delete(start, key)
		}
	}
	return start
}
