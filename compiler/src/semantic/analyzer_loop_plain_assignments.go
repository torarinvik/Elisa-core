package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// plainLoopAssignments returns the body with each compound assignment to an integer binding
// (`count += step`) written as the plain assignment it stands for (`count <- count + step`),
// also inside the arms of an `if`. Statements it does not rewrite are shared with the input,
// so the leading contract clauses keep their identity.
func (a *Analyzer) plainLoopAssignments(body []ast.Stmt) []ast.Stmt {
	plain := make([]ast.Stmt, len(body))
	for i, stmt := range body {
		switch n := stmt.(type) {
		case *ast.AugAssignStmt:
			plain[i] = a.plainLoopAssignment(n)
		case *ast.IfStmt:
			arms := *n
			arms.Then = a.plainLoopAssignments(n.Then)
			arms.Elifs = make([]ast.ElifClause, len(n.Elifs))
			for j, clause := range n.Elifs {
				clause.Body = a.plainLoopAssignments(clause.Body)
				arms.Elifs[j] = clause
			}
			if n.Else != nil {
				arms.Else = a.plainLoopAssignments(n.Else)
			}
			plain[i] = &arms
		default:
			plain[i] = stmt
		}
	}
	return plain
}

func (a *Analyzer) plainLoopAssignment(stmt *ast.AugAssignStmt) ast.Stmt {
	operators := map[lexer.TokenKind]lexer.TokenKind{
		lexer.TOKEN_PLUSEQ:  lexer.TOKEN_PLUS,
		lexer.TOKEN_MINUSEQ: lexer.TOKEN_MINUS,
		lexer.TOKEN_STAREQ:  lexer.TOKEN_STAR,
	}
	operator, arithmetic := operators[stmt.Op]
	target, named := stmt.Target.(*ast.Ident)
	if !arithmetic || !named || stmt.CollectionAppend != nil || a.currentScope == nil {
		return stmt
	}
	sym, found := a.currentScope.Lookup(target.Name)
	if !found || sym == nil {
		return stmt
	}
	if _, _, integer := smtIntWidthSign(sym.Type); !integer {
		return stmt
	}
	read := &ast.Ident{Position: target.Position, Name: target.Name}
	value := &ast.BinaryExpr{Position: stmt.Position, Op: operator, Left: read, Right: stmt.Value}
	a.exprTypes[read] = sym.Type
	a.exprTypes[value] = sym.Type
	return &ast.AssignStmt{Position: stmt.Position, Target: target, Value: value}
}
