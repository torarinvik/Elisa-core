package semantic

import "elisacore/src/ast"

// View provenance at the join after a match statement.
//
// Each arm body is analyzed against a private copy of the provenance map
// (analyzer_flow_region_ref_join.go explains the join). A view assigned in one
// arm (`local <- inner.as_sview()`) must flow out of the match, or a later
// store into a longer-lived region is judged against the state before the
// match. The arms of every kind of match go through
// analyzeBlockWithAffineClonePrepared, which hands its fallthrough map to the
// collector installed here.

// matchArmRegionRefPath is the fallthrough provenance of one arm body, keyed by the
// body's first statement so the join can tell which arm produced it.
type matchArmRegionRefPath struct {
	first *ast.Stmt
	refs  map[*Symbol]regionRefState
}

// analyzeMatchStmt analyzes a match statement and joins the provenance of the
// arms that can run and fall through. The state before the match joins in too,
// unless some arm is certain to run: an unguarded catch-all, or the arm whose
// literal equals a constant scrutinee.
func (a *Analyzer) analyzeMatchStmt(stmt *ast.MatchStmt) {
	entry := a.currentRegionRefs
	collected := []matchArmRegionRefPath{}
	saved := a.matchArmRegionRefs
	a.matchArmRegionRefs = &collected
	a.analyzeMatchStmtArms(stmt)
	a.matchArmRegionRefs = saved
	if len(collected) == 0 {
		return
	}
	reachable, someArmRuns := a.reachableMatchArms(stmt)
	paths := []map[*Symbol]regionRefState{}
	for _, path := range collected {
		if reachable[path.first] {
			paths = append(paths, path.refs)
		}
	}
	if !someArmRuns {
		paths = append(paths, entry)
	}
	a.joinCurrentRegionRefs(paths)
}

// reachableMatchArms marks, by first body statement, the arms that can run. An arm
// guarded by a constant false never runs; with a constant integer scrutinee, a literal
// arm of another value never runs, and no arm after an unguarded match runs.
func (a *Analyzer) reachableMatchArms(stmt *ast.MatchStmt) (map[*ast.Stmt]bool, bool) {
	reachable := map[*ast.Stmt]bool{}
	scrutinee, constantScrutinee := a.constIntValue(stmt.Value)
	for _, arm := range stmt.Arms {
		if len(arm.Body) == 0 {
			continue
		}
		if arm.Guard != nil {
			if value, constant := a.evalConstBoolExpr(arm.Guard); constant && !value {
				continue
			}
		}
		_, wildcard := arm.Pattern.(*ast.MatchWildcardPattern)
		matches := wildcard
		if literal, isLiteral := arm.Pattern.(*ast.MatchLiteralPattern); isLiteral && constantScrutinee {
			value, constant := a.constIntValue(literal.Value)
			if constant && value != scrutinee {
				continue
			}
			matches = constant
		}
		reachable[&arm.Body[0]] = true
		if matches && arm.Guard == nil {
			return reachable, true
		}
	}
	return reachable, false
}

// collectMatchArmRegionRefs runs one block. When the block is an arm of the match
// statement being analyzed, its fallthrough provenance is recorded for the join.
// Blocks nested inside the arm run without the collector.
func (a *Analyzer) collectMatchArmRegionRefs(stmts []ast.Stmt, scope *Scope) (map[*Symbol]regionState, map[*Symbol]regionRefState) {
	collector := a.matchArmRegionRefs
	a.matchArmRegionRefs = nil
	branchRegions, branchRegionRefs := a.analyzeBlockWithRegionCloneCapture(stmts, scope)
	a.matchArmRegionRefs = collector
	if collector != nil && branchRegionRefs != nil && len(stmts) != 0 && !blockDefinitelyExits(stmts) {
		*collector = append(*collector, matchArmRegionRefPath{first: &stmts[0], refs: branchRegionRefs})
	}
	return branchRegions, branchRegionRefs
}
