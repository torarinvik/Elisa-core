package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"strconv"
)

func (a *Analyzer) cursorImplementation(source Type) (*StaticImpl, bool, bool) {
	receiver := stripRefForBounds(source)
	switch receiver.(type) {
	case *StructType, *GenericInstanceType:
	default:
		return nil, false, false
	}
	if impl, ok := LookupStaticImpl(a.staticImpls, "Iterable", receiver); ok {
		return impl, false, true
	}
	impl, ok := LookupStaticImpl(a.staticImpls, "ScopedIterable", receiver)
	return impl, true, ok
}

// Queries and comprehensions supply their sink later, during emission.
// Check the same cursor declarations and method calls as an ordinary loop.
func (a *Analyzer) expressionLoopInfo(source ast.Expr, typ Type, name string, prefix *[]ast.Stmt) (iterLoopSourceInfo, bool) {
	impl, _, ok := a.cursorImplementation(typ)
	if !ok {
		return a.resolveIterLoopSourceInfo(source, typ)
	}
	item := impl.Methods["__item__"]
	if item == nil {
		return iterLoopSourceInfo{}, false
	}
	loop := &ast.IterForStmt{Position: source.Pos(), Source: source, Pattern: &ast.MoveBindNamePattern{Position: source.Pos(), Name: name}}
	a.analyzeProtocolLoop(loop, typ)
	*prefix = loop.ProtocolLoop
	return iterLoopSourceInfo{ItemType: item.Type.(*FuncType).Return}, true
}

// Lower protocol walks before checking their bodies so ordinary call,
// ownership, and scope-exit checks apply to the synthesized operations.
func (a *Analyzer) analyzeProtocolLoop(loop *ast.IterForStmt, source Type) bool {
	impl, scoped, ok := a.cursorImplementation(source)
	if !ok {
		return false
	}
	binding, simple := loop.Pattern.(*ast.MoveBindNamePattern)
	if !simple || loop.Mode != ast.IterBindValue || loop.MovedSource || loop.Reverse || loop.PatternFilter != nil {
		a.errorf(loop.Pos(), "cursor iteration requires a forward value binding")
		return true
	}
	if item := impl.Methods["__item__"]; item != nil && a.containsAffineHandleValues(item.Type.(*FuncType).Return, map[string]bool{}) {
		a.errorf(loop.Pos(), "cursor iteration requires copyable items")
		return true
	}
	if a.containsAffineHandleValues(impl.AssociatedTypes["Cursor"], map[string]bool{}) {
		a.errorf(loop.Pos(), "cursor iteration requires a copyable Cursor")
		return true
	}
	pos := loop.Pos()
	id := func(name string) *ast.Ident { return &ast.Ident{Position: pos, Name: name} }
	// Nested walks have independent storage even during a nonlocal unwind.
	prefix := "__elisa.sequence." + strconv.Itoa(pos.Offset) + "."
	cursor, first, src := prefix+"cursor", prefix+"first", prefix+"source"
	var block []ast.Stmt
	sourceName := src
	if name, ok := loop.Source.(*ast.Ident); ok {
		sourceName = name.Name
	} else {
		block = append(block, &ast.VarDeclStmt{Position: pos, Name: src, Value: loop.Source})
	}
	call := func(method string, args ...ast.Expr) ast.Expr {
		return &ast.CallExpr{Position: pos, Func: &ast.FieldExpr{Position: pos, Object: id(sourceName), Field: method}, Args: args}
	}
	start := "__start__"
	if scoped {
		start = "__open_cursor__"
	}
	block = append(block, &ast.VarDeclStmt{Position: pos, Name: cursor, Mutable: true, Value: call(start)})
	advance := &ast.AssignStmt{Position: pos, Target: id(cursor), Value: call("__advance__", id(cursor))}
	more := call("__more__", id(cursor))
	walk := &ast.WhileStmt{Position: pos, Cond: more, Captures: []string{cursor}}
	if scoped {
		closeCursor := &ast.ExprStmt{Position: pos, Expr: call("__close_cursor__", id(cursor))}
		block = append(block, &ast.DeferStmt{Position: pos, Mode: ast.DeferModeBlock, Body: []ast.Stmt{closeCursor}},
			&ast.VarDeclStmt{Position: pos, Name: first, Mutable: true, Value: &ast.BoolLit{Position: pos, Value: true}})
		walk.Cond = &ast.BoolLit{Position: pos, Value: true}
		walk.Captures = append(walk.Captures, first)
		started := &ast.AssignStmt{Position: pos, Target: id(first), Value: &ast.BoolLit{Position: pos}}
		walk.Body = []ast.Stmt{
			&ast.IfStmt{Position: pos, Cond: id(first), Then: []ast.Stmt{started}, Else: []ast.Stmt{advance}},
			&ast.IfStmt{Position: pos, Cond: &ast.UnaryExpr{Position: pos, Op: lexer.TOKEN_NOT, Operand: more}, Then: []ast.Stmt{&ast.BreakStmt{Position: pos}}},
		}
	}
	walk.Body = append(walk.Body, &ast.VarDeclStmt{Position: binding.Pos(), Name: binding.Name, Value: call("__item__", id(cursor))})
	if !scoped {
		walk.Body = append(walk.Body, advance)
	}
	for _, test := range []ast.Expr{loop.WhereFilter, loop.Filter} {
		if test != nil {
			walk.Body = append(walk.Body, &ast.IfStmt{Position: pos, Cond: &ast.UnaryExpr{Position: pos, Op: lexer.TOKEN_NOT, Operand: test}, Then: []ast.Stmt{&ast.ContinueStmt{Position: pos}}})
		}
	}
	walk.Body = append(walk.Body, loop.Body...)
	loop.ProtocolLoop = append(block, walk)
	a.analyzeBlock(loop.ProtocolLoop)
	return true
}
