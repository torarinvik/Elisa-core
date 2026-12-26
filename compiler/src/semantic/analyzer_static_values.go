package semantic

import (
	"elisacore/src/ast"
)

// A value block may end in a `static if`. The parser leaves such a value as a block of the
// `static if` alone, since the branch that the target takes may depend on the program's constants.
// settleStaticValues puts the statements and the value of the taken branch in its place, before any
// pass reads a body, so no later pass has to know the form.

// staticValueChoice is the `static if` whose taken branch BLOCK stands for, or nil. The block of
// `_ =` has the same form where nothing is wanted of it; callers leave that one out.
func staticValueChoice(block *ast.ExprBlock) *ast.StaticIfStmt {
	if block == nil || block.Value != nil || len(block.Stmts) != 1 {
		return nil
	}
	choice, _ := block.Stmts[0].(*ast.StaticIfStmt)
	return choice
}

// forEachStaticValue visits the unsettled choices under root, outer ones first.
func forEachStaticValue(root any, visit func(block *ast.ExprBlock, choice *ast.StaticIfStmt)) {
	discarded := map[*ast.ExprBlock]bool{}
	walkPruned(root, func(node any) bool {
		switch n := node.(type) {
		case *ast.DiscardStmt:
			if block, ok := n.Value.(*ast.ExprBlock); ok && block != nil {
				discarded[block] = true
			}
		case *ast.ExprBlock:
			if choice := staticValueChoice(n); choice != nil && !discarded[n] {
				visit(n, choice)
			}
		}
		return true
	})
}

func hasStaticValue(root any) bool {
	found := false
	forEachStaticValue(root, func(*ast.ExprBlock, *ast.StaticIfStmt) { found = true })
	return found
}

func (a *Analyzer) settleStaticValues(decls []scopedDecl) {
	for _, scoped := range decls {
		a.withResolutionContext(scoped.Namespace, scoped.Usings, func() {
			forEachStaticValue(scoped.Decl, a.settleStaticValue)
		})
	}
}

// settleStaticValue leaves a choice whose condition is not known yet, such as one on a type
// parameter, as it is; analyzeExprBlockWithExpected refuses it.
func (a *Analyzer) settleStaticValue(block *ast.ExprBlock, choice *ast.StaticIfStmt) {
	branch, known := a.knownStaticBranch(choice)
	if !known || len(branch) == 0 {
		return
	}
	// The conditions stay, with empty branches. Analysis evaluates them where they stand, so one
	// that names a parameter or a local, and not the constant of the same name, is refused.
	conditions := *choice
	conditions.Then, conditions.Else = nil, nil
	conditions.Elifs = append([]ast.StaticElifClause(nil), choice.Elifs...)
	for i := range conditions.Elifs {
		conditions.Elifs[i].Body = nil
	}
	statements := append([]ast.Stmt{&conditions}, branch...)
	if value, ok := branch[len(branch)-1].(*ast.ExprStmt); ok {
		block.Stmts, block.Value = statements[:len(statements)-1], value.Expr
		return
	}
	block.Stmts = statements
}

func (a *Analyzer) knownStaticBranch(choice *ast.StaticIfStmt) ([]ast.Stmt, bool) {
	taken, known := a.evalConstBoolExpr(choice.Cond)
	if !known || taken {
		return choice.Then, known
	}
	for _, elif := range choice.Elifs {
		taken, known := a.evalConstBoolExpr(elif.Cond)
		if !known || taken {
			return elif.Body, known
		}
	}
	return choice.Else, true
}
