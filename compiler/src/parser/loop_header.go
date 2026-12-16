package parser

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// docs/119 §3 — loop expression headers. `for x in xs |acc = 0| -> acc:` and
// `while cond |i = 0|:` introduce loop-private mutable accumulators; the
// optional `-> yield` makes the loop a value (evaluated against the final
// accumulator state, whether the loop finishes or `break`s).
//
// Implementation is a pure parser desugar onto existing nodes:
//   with `->`:  ExprStmt( ExprBlock{ decls…, loop } yielding YIELD )
//   without:    ScopeStmt{ decls…, loop }   (privacy without a value)
// so scoping, break-yields-current-state, analysis, and codegen are all the
// already-tested ExprBlock/ScopeStmt paths.

type loopHeader struct {
	pos      lexer.Pos
	decls    []ast.Stmt
	captures []string // docs/119 §6: outer mutables threaded through the loop
	yield    ast.Expr
}

func loopBreakTarget(hdr *loopHeader) string {
	if hdr != nil {
		if ident, ok := hdr.yield.(*ast.Ident); ok {
			for _, decl := range hdr.decls {
				if variable, ok := decl.(*ast.VarDeclStmt); ok && variable.Name == ident.Name {
					return ident.Name
				}
			}
		}
	}
	return ""
}

// loopHeaderDeclsAt reports whether tokens[i:] begins a loop-header. Two shapes are
// accepted, both disambiguated from a bitwise `|` in the iterable/condition:
//
//   - a decl-led header `| IDENT = …` — `=` cannot appear inside an expression, so
//     `xs | mask` can never match; and
//   - a capture header `| IDENT … |` whose CLOSING pipe is immediately followed by `:`
//     or `->` (docs/119 §6). A bitwise `a | b | c` never satisfies this: its second
//     top-level pipe is followed by another operand, not the loop's `:`/`->`.
func (p *Parser) loopHeaderDeclsAt(i int) bool {
	if p.hasToken(i+2) && p.tokenAt(i).Kind == lexer.TOKEN_PIPE && p.loopHeaderNameAt(i+1) && p.tokenAt(i+2).Kind == lexer.TOKEN_ASSIGN {
		return true
	}
	return p.captureHeaderAt(i)
}

// loopHeaderNameAt reports whether tokens[i] can open a header item: an identifier, or a
// keyword spelled like one (`|zeroed: i32 = 1|`) followed by what follows a header name, so
// that parseLoopHeader can say the keyword cannot name a value instead of the header being
// read as a bitwise `|`.
func (p *Parser) loopHeaderNameAt(i int) bool {
	if !p.hasToken(i) {
		return false
	}
	if p.tokenAt(i).Kind == lexer.TOKEN_IDENT {
		return true
	}
	if !isReservedWordToken(p.tokenAt(i)) || !p.hasToken(i+1) {
		return false
	}
	switch p.tokenAt(i + 1).Kind {
	case lexer.TOKEN_ASSIGN, lexer.TOKEN_COLON, lexer.TOKEN_COMMA, lexer.TOKEN_PIPE:
		return true
	}
	return false
}

// captureHeaderAt reports whether tokens[i:] is a `| item, … |` header terminated by a
// closing pipe immediately followed by `:` or `->`. Items begin with an identifier; a
// top-level `|` (outside ()[]{}) closes the header, so an init with a bitwise `|` must
// be parenthesized (same rule as decl headers).
func (p *Parser) captureHeaderAt(i int) bool {
	if !p.hasToken(i+1) || p.tokenAt(i).Kind != lexer.TOKEN_PIPE || !p.loopHeaderNameAt(i+1) {
		return false
	}
	depth := 0
	for j := i + 1; p.hasToken(j); j++ {
		switch p.tokenAt(j).Kind {
		case lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET, lexer.TOKEN_LBRACE:
			depth++
		case lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET, lexer.TOKEN_RBRACE:
			if depth > 0 {
				depth--
			}
		case lexer.TOKEN_PIPE:
			if depth == 0 {
				// Closing pipe — a header only if the loop body / yield follows directly.
				return p.hasToken(j+1) &&
					(p.tokenAt(j+1).Kind == lexer.TOKEN_COLON || p.tokenAt(j+1).Kind == lexer.TOKEN_ARROW)
			}
		case lexer.TOKEN_NEWLINE, lexer.TOKEN_EOF:
			if depth == 0 {
				return false // reached line end without a closing pipe — not a header
			}
			// NB: a `:` is NOT a scan terminator — a typed accumulator (`|n: T = 0|`)
			// carries a depth-0 `:` inside the header, before the closing pipe. The
			// single-line NEWLINE bound already keeps the scan from reaching the loop
			// body, and the closing-pipe test still requires a following `:`/`->`.
		}
	}
	return false
}

func (p *Parser) loopHeaderDeclsAhead() bool {
	return p.loopHeaderDeclsAt(p.pos)
}

// parseLoopValueExpr parses an inline value-form loop in expression position — the
// same-line spelling of a docs/119 §3 loop expression (`x = for i in xs |acc = 0| -> acc:`
// / `x = while cond |i = 0| -> i:`). The canonical block-RHS spelling (`x: T =` NEWLINE
// INDENT `for …`) is handled at the `=` site before control reaches here; this admits the
// one-line form by treating the loop keyword as a value-expression atom, delegating to the
// ordinary statement parser and unwrapping its `-> yield` desugar (an ExprStmt wrapping the
// ExprBlock that wrapLoopHeader builds). A loop with no `-> yield` is not a value, so it is
// a hard error here rather than a silently-void expression.
func (p *Parser) parseLoopValueExpr(kind string) ast.Expr {
	pos := p.cur().Pos
	var stmt ast.Stmt
	if kind == "while" {
		stmt = p.parseWhile()
	} else {
		stmt = p.parseForStmt()
	}
	if es, ok := stmt.(*ast.ExprStmt); ok {
		if _, isBlock := es.Expr.(*ast.ExprBlock); isBlock {
			return es.Expr
		}
	}
	p.errorAt(pos, "a `%s` loop used as a value needs a `-> yield` accumulator header (e.g. `%s … |acc = 0| -> acc:`) (docs/119 §3)", kind, kind)
	return &ast.NullLit{Position: pos}
}

// parseLoopHeader parses `|name = expr, ...| [-> yield]`. Each decl becomes a
// mutable local initialized once, before the first iteration. An initializer
// containing a top-level bitwise `|` needs parens.
func (p *Parser) parseLoopHeader() *loopHeader {
	hdr := &loopHeader{pos: p.cur().Pos}
	p.expect(lexer.TOKEN_PIPE)
	// docs/119 §6.3: a header name is ONE accumulator or ONE capture. Declaring and
	// capturing the same name is shadow ambiguity; capturing it twice is a duplicate.
	// (Two accumulators of one name are the analyzer's existing duplicate-local error.)
	declared := map[string]bool{}
	captured := map[string]bool{}
	for {
		if p.loopHeaderNameAt(p.pos) && p.cur().Kind != lexer.TOKEN_IDENT {
			p.reportReservedWordAsName(p.cur())
			p.rewriteTokenKind(p.pos, lexer.TOKEN_IDENT)
		}
		nameTok := p.expect(lexer.TOKEN_IDENT)
		// Optional `: T` type annotation on an accumulator (`|n: u32 = 0|`) — for when
		// the accumulator's type can't be inferred from its initializer alone.
		var declType ast.TypeExpr
		if p.match(lexer.TOKEN_COLON) {
			declType = p.parseTypeExpr()
		}
		if !p.match(lexer.TOKEN_ASSIGN) {
			if declType != nil {
				p.errorf("loop accumulator %q needs an initializer (write `%s: T = init`)", nameTok.Text, nameTok.Text)
			}
			// Bare name — a capture of an outer mutable (docs/119 §6).
			if captured[nameTok.Text] {
				p.errorAt(nameTok.Pos, "loop header captures %q twice (docs/119 §6.3)", nameTok.Text)
			} else if declared[nameTok.Text] {
				p.errorAt(nameTok.Pos, "loop header both declares and captures %q (docs/119 §6.3)", nameTok.Text)
			}
			captured[nameTok.Text] = true
			hdr.captures = append(hdr.captures, nameTok.Text)
			if !p.match(lexer.TOKEN_COMMA) {
				break
			}
			continue
		}
		// The initializer ends at the first top-level `,` or `|` (a bitwise `|`
		// inside an initializer needs parens) — sub-parse the slice so the
		// expression grammar cannot eat the header's closing pipe as an operator.
		end := p.pos
		depth := 0
	initScan:
		for p.hasToken(end) {
			switch p.tokenAt(end).Kind {
			case lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET, lexer.TOKEN_LBRACE:
				depth++
			case lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET, lexer.TOKEN_RBRACE:
				if depth > 0 {
					depth--
				}
			case lexer.TOKEN_COMMA, lexer.TOKEN_PIPE, lexer.TOKEN_COLON, lexer.TOKEN_NEWLINE, lexer.TOKEN_EOF:
				if depth == 0 {
					break initScan
				}
			}
			end++
		}
		init := p.parseForHeaderSlice(end, p.tokenAtOrLast(end).Pos)
		if captured[nameTok.Text] {
			p.errorAt(nameTok.Pos, "loop header both declares and captures %q (docs/119 §6.3)", nameTok.Text)
		}
		declared[nameTok.Text] = true
		// An accumulator can always be rebound. Its explicit type controls
		// whether a view or reference can also write through to its source.
		hdr.decls = append(hdr.decls, &ast.VarDeclStmt{Position: nameTok.Pos, Name: nameTok.Text, Mutable: true, BindingExplicit: declType != nil, Type: declType, Value: init})
		if !p.match(lexer.TOKEN_COMMA) {
			break
		}
	}
	p.expect(lexer.TOKEN_PIPE)
	if p.match(lexer.TOKEN_ARROW) {
		hdr.yield = p.parseValueExprAllowTuple()
	}
	return hdr
}

// wrapLoopHeader attaches a parsed loop header to its loop statement.
func (p *Parser) wrapLoopHeader(hdr *loopHeader, loop ast.Stmt) ast.Stmt {
	if hdr == nil {
		return loop
	}
	stmts := append(append([]ast.Stmt(nil), hdr.decls...), loop)
	if hdr.yield != nil {
		// docs/119 §6: a value-form loop is an ExprBlock; captures license the loop body
		// to mutate the named outer bindings (E4 exemption). The header is the loop's
		// mutation contract.
		return &ast.ExprStmt{Position: hdr.pos, Expr: &ast.ExprBlock{Position: hdr.pos, Stmts: stmts, Value: hdr.yield, Captures: hdr.captures}}
	}
	// Statement form (no `->`): the decls are loop-private but there is no value.
	// The captures ride the loop node as its declared mutation manifest
	// (`while parser.accept(k) |parser|:` — docs/120 §9/§10 licensing).
	if w, ok := loop.(*ast.WhileStmt); ok && len(hdr.captures) > 0 {
		w.Captures = append([]string(nil), hdr.captures...)
	}
	// `if true:` is the scoped wrapper (folded at O2); ScopeStmt requires a guard.
	return &ast.IfStmt{Position: hdr.pos, Cond: &ast.BoolLit{Position: hdr.pos, Value: true}, Then: stmts}
}
