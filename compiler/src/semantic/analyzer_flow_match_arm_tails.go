package semantic

import (
	"slices"

	"elisacore/src/ast"
)

// A value-position `match` runs each arm's statements before the arm's last expression, which
// is the arm's value, as the tail of a value-position `if` branch is:
//
//	chosen: Token =
//	    match choice:
//	        1:
//	            raised: Token = bump(move token)
//	            move raised
//	        _:
//	            move token
//
// The destination takes that value after the match has joined its arms, so, as for an `if`
// value's branch tails (analyzer_flow_ternary_branches.go), each arm's tail moves from that
// arm's own state: the join with the arm's changes put back and every other arm's undone.
// Read from the join instead, `token` would be live (only the first arm's statements consumed
// it) and `raised` out of scope, and nothing would consume the value a tail moves out.

// matchArmTail is what one arm of a value-position match did to the affine values before its
// tail, and the scope the arm's tail is read in.
type matchArmTail struct {
	changes affineStateChanges
	scope   *Scope
	affine  bool // the tail may move a linear or affine value
}

// recordMatchArmTail records, for the arm `body` analyzed in `scope` from the affine state
// `entry` to the state `after`, what the arm changed before its tail. Only an arm that ends
// in an expression and runs to its end has a tail. Only a tail that may carry a linear or affine
// value can move one; one that may carry region references is kept for its scope.
func (a *Analyzer) recordMatchArmTail(body []ast.Stmt, scope *Scope, valueType Type, entry, after map[affineValueKey]affineValueState) {
	if len(body) == 0 || blockDefinitelyExits(body) {
		return
	}
	tail, ok := body[len(body)-1].(*ast.ExprStmt)
	if !ok || tail == nil {
		return
	}
	if unionType, ok := valueType.(*ErrorUnionType); ok && unionType != nil {
		valueType = unionType.Value
	}
	affine := a.containsAffineHandleValues(valueType, map[string]bool{})
	if !affine && (len(a.programRegions) == 0 || !a.typeCanContainRegionRefs(valueType, map[string]bool{})) {
		return
	}
	if a.valueMatchArmTails == nil {
		a.valueMatchArmTails = map[*ast.ExprStmt]matchArmTail{}
	}
	record := matchArmTail{scope: scope, affine: affine}
	if affine {
		record.changes = affineChangesSince(entry, after)
	}
	a.valueMatchArmTails[tail] = record
}

// consumeAffineMatchArmTails moves the tail of the arm of `n` that runs into the destination.
// Exactly one arm runs, so each tail is consumed from its own arm's state and the outcomes
// meet afterwards: a value only some arms move is still owed on the paths of the others.
// Alternatives fanned out of one `A | B:` arm share its body and so its tail, moved once.
func (a *Analyzer) consumeAffineMatchArmTails(n *ast.MatchExpr, expected Type, reason string) {
	tails := make([]*ast.ExprStmt, 0, len(n.Arms))
	records := make([]matchArmTail, 0, len(n.Arms))
	for _, arm := range n.Arms {
		if len(arm.Body) == 0 {
			continue
		}
		tail, ok := arm.Body[len(arm.Body)-1].(*ast.ExprStmt)
		if !ok || tail == nil {
			continue
		}
		record, recorded := a.valueMatchArmTails[tail]
		if !recorded || !record.affine || slices.Contains(tails, tail) {
			continue
		}
		tails = append(tails, tail)
		records = append(records, record)
	}
	if len(tails) == 0 {
		return
	}
	joined := a.cloneAffineValueStates()
	outer := a.currentScope
	var merged map[affineValueKey]affineValueState
	for index, tail := range tails {
		others := make([]affineStateChanges, 0, len(records)-1)
		for other, record := range records {
			if other != index {
				others = append(others, record.changes)
			}
		}
		a.currentAffineValues = affinePathStart(joined, records[index].changes, others)
		a.currentScope = records[index].scope
		a.consumeAffineValueExpr(tail.Expr, expected, reason)
		merged = mergeAffineValueStates(merged, a.currentAffineValues)
	}
	a.currentScope = outer
	a.currentAffineValues = merged
}
