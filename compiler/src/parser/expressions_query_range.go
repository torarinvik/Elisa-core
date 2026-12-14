package parser

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// peekValueRangeOp reports whether the next token is a range operator that continues a
// value range such as `0..<n`, `0..=n` or `n..>0`.
func (p *Parser) peekValueRangeOp() bool {
	switch p.peek() {
	case lexer.TOKEN_RANGE, lexer.TOKEN_RANGE_LT, lexer.TOKEN_RANGE_GT, lexer.TOKEN_RANGE_LE:
		return true
	}
	return false
}

// parseRangeQueryTail parses the rest of `any|all|count NAME in START ..< END where COND`
// after START. `any` and `all` lower to a counting loop that short-circuits on the first
// decision:
//
//	{ result: mutable bool = seed;  for NAME in START ..< END: if decision: result <- !seed; break;  result }
//
// `any` seeds false and decides on COND; `all` seeds true and decides on `not COND`. `count`
// lowers to a loop that counts the values where COND holds, as a `usize` like every `count`:
//
//	{ result: mutable usize = 0;  for NAME in START ..< END: if COND: result += 1;  result }
//
// The binder takes the range's integer type exactly as a `for` loop over the same range does.
// The other query kinds, a step, a pattern filter and extra binders have no range form.
func (p *Parser) parseRangeQueryTail(pos lexer.Pos, kind ast.QueryExprKind, kindText string, name string, pattern ast.MoveBindPattern, start ast.Expr) ast.Expr {
	rangeOp, rangePos := p.consumeValueRangeOp()
	end := p.withInMembershipDisabled(func() ast.Expr {
		return p.withWhereExprDisabled(func() ast.Expr { return p.withTernaryDisabled(p.parseExpr) })
	})
	if p.peekValueRangeOp() {
		p.errorAt(p.cur().Pos, "a query over a range takes no step")
		p.advance()
		p.withWhereExprDisabled(func() ast.Expr { return p.withTernaryDisabled(p.parseExpr) })
	}
	if kind != ast.QueryExprAny && kind != ast.QueryExprAll && kind != ast.QueryExprCount {
		p.errorAt(pos, "`%s` has no range form; only `any`, `all` and `count` query a numeric range", kindText)
	}
	if pattern != nil {
		p.errorAt(pos, "a query over a range binds one name")
	}
	p.expectIdentText("where")
	if p.peekWhereViewPatternFilter() {
		p.errorAt(p.cur().Pos, "a query over a range takes a boolean `where` condition, not a pattern")
	}
	condition := p.parseExpr()
	resultName := fmt.Sprintf("__elisa_query_result_%d_%d", pos.Line, pos.Col)
	result := func() ast.Expr { return &ast.Ident{Position: pos, Name: resultName} }
	loopOp, loopEnd := ast.HalfOpenRangeLoop(rangeOp, end, rangePos)
	if kind == ast.QueryExprCount {
		tally := []ast.Stmt{&ast.AugAssignStmt{Position: pos, Op: lexer.TOKEN_PLUSEQ, Target: result(), Value: &ast.IntLit{Position: pos, Value: "1", Suffix: "usize"}}}
		loop := &ast.ForStmt{Position: pos, Name: name, Start: start, End: loopEnd, Op: loopOp, Body: []ast.Stmt{&ast.IfStmt{Position: pos, Cond: condition, Then: tally}}}
		return &ast.ExprBlock{
			Position: pos,
			Stmts: []ast.Stmt{
				&ast.VarDeclStmt{Position: pos, Name: resultName, Mutable: true, Type: &ast.NamedType{Position: pos, Name: "usize"}, Value: &ast.IntLit{Position: pos, Value: "0", Suffix: "usize"}},
				loop,
			},
			Value: result(),
		}
	}
	universal := kind == ast.QueryExprAll
	decision := condition
	if universal {
		decision = &ast.UnaryExpr{Position: pos, Op: lexer.TOKEN_NOT, Operand: condition}
	}
	decide := []ast.Stmt{
		&ast.AssignStmt{Position: pos, Target: result(), Value: &ast.BoolLit{Position: pos, Value: !universal}},
		&ast.BreakStmt{Position: pos},
	}
	loop := &ast.ForStmt{Position: pos, Name: name, Start: start, End: loopEnd, Op: loopOp, Body: []ast.Stmt{&ast.IfStmt{Position: pos, Cond: decision, Then: decide}}}
	return &ast.ExprBlock{
		Position: pos,
		Stmts: []ast.Stmt{
			&ast.VarDeclStmt{Position: pos, Name: resultName, Mutable: true, Type: &ast.NamedType{Position: pos, Name: "bool"}, Value: &ast.BoolLit{Position: pos, Value: universal}},
			loop,
		},
		Value: result(),
	}
}
