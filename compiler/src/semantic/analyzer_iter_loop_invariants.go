package semantic

import (
	"slices"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// Inductive invariants for loops over a view or dynamic array. `for item in source: body`
// and `for index, item in source.enumerate(): body` run exactly like
//
//	for index in 0..<source.len:
//	    item = source[index]
//	    body
//
// when the loop is unfiltered, runs forward, copies each element, and its source is read
// without effects and keeps its length (the range prover rejects a source the body writes; a
// relocatable dynamic array is locked while it is iterated). The range-loop prover then proves
// the leading `invariant` clauses. An invariant that names the element binding is declined:
// it would be read before the element is bound.
func (a *Analyzer) proveIterLoopInvariants(stmt *ast.IterForStmt) (proven []*ast.ContractStmt, exitFacts []ast.Expr) {
	if a == nil || stmt == nil || a.currentScope == nil || !a.smtEnabled {
		return nil, nil
	}
	invs := leadingInvariants(stmt.Body)
	if len(invs) == 0 || stmt.Reverse || stmt.MovedSource || stmt.Mode != ast.IterBindValue {
		return nil, nil
	}
	if stmt.Filter != nil || stmt.WhereFilter != nil || stmt.PatternFilter != nil || len(stmt.ProtocolLoop) != 0 {
		return nil, nil
	}
	source, index, item, ok := iterLoopIndexedShape(stmt)
	if !ok {
		return nil, nil
	}
	field := "len"
	switch stripRefForBounds(a.exprType(source)).(type) {
	case *ViewType:
	case *DArrayType:
		field = "count"
	default:
		return nil, nil
	}
	for _, inv := range invs {
		if item != "_" && slices.Contains(exprIdentNames(inv.Cond), item) {
			return nil, nil
		}
	}
	usize := a.namedTypes["usize"]
	pos := stmt.Pos()
	length := &ast.FieldExpr{Position: pos, Object: source, Field: field}
	a.exprTypes[length] = usize
	zero := &ast.IntLit{Position: pos, Value: "0"}
	a.exprTypes[zero] = usize
	body := append([]ast.Stmt(nil), stmt.Body...)
	if item != "_" {
		cursor := &ast.Ident{Position: pos, Name: index}
		a.exprTypes[cursor] = usize
		element := &ast.IndexExpr{Position: pos, Object: source, Index: cursor}
		if elementType, ok := elementTypeOfIndexable(stripRefForBounds(a.exprType(source))); ok {
			a.exprTypes[element] = elementType
		}
		bind := &ast.VarDeclStmt{Position: pos, Name: item, Value: element}
		body = slices.Insert(body, len(invs), ast.Stmt(bind))
	}
	counted := &ast.ForStmt{Position: pos, Name: index, Start: zero, End: length, Op: lexer.TOKEN_RANGE_LT, Body: body}
	return a.proveForRangeInvariants(counted, usize)
}

// recordEnumeratePositionFact records, for the body of `for index, item in source.enumerate()`
// over a view or dynamic array, that the position lies below the source's length. It holds
// on every iteration, whatever the direction or filter; a write to the source in the body
// retires it like any other fact about the source.
func (a *Analyzer) recordEnumeratePositionFact(stmt *ast.IterForStmt, loopScope *Scope) {
	if a == nil || stmt == nil || loopScope == nil || !a.smtEnabled || stmt.MovedSource {
		return
	}
	source, index, _, ok := iterLoopIndexedShape(stmt)
	if !ok || index == "$position" || !sideEffectFreeExpr(source, 0) {
		return
	}
	field := "len"
	switch stripRefForBounds(a.exprType(source)).(type) {
	case *ViewType:
	case *DArrayType:
		field = "count"
	default:
		return
	}
	usize := a.namedTypes["usize"]
	pos := stmt.Pos()
	cursor := &ast.Ident{Position: pos, Name: index}
	a.exprTypes[cursor] = usize
	length := &ast.FieldExpr{Position: pos, Object: source, Field: field}
	a.exprTypes[length] = usize
	below := &ast.BinaryExpr{Position: pos, Op: lexer.TOKEN_LT, Left: cursor, Right: length}
	a.exprTypes[below] = a.namedTypes["bool"]
	a.recordSMTAssertFactInScope(loopScope, below)
}

// iterLoopIndexedShape splits a loop header into its source, the name of its position and the
// name of its element. A loop without a position binding gets a name no program can spell.
func iterLoopIndexedShape(stmt *ast.IterForStmt) (source ast.Expr, index, item string, ok bool) {
	switch pattern := stmt.Pattern.(type) {
	case *ast.MoveBindNamePattern:
		return stmt.Source, "$position", pattern.Name, true
	case *ast.MoveBindTuplePattern:
		if len(pattern.Args) != 2 || pattern.Args[0].Field != "" || pattern.Args[1].Field != "" {
			return nil, "", "", false
		}
		if pattern.Args[0].Name == "_" || pattern.Args[0].Name == pattern.Args[1].Name {
			return nil, "", "", false
		}
		call, isCall := stmt.Source.(*ast.CallExpr)
		if !isCall {
			return nil, "", "", false
		}
		switch callee := call.Func.(type) {
		case *ast.FieldExpr:
			if callee.Field == "enumerate" && len(call.Args) == 0 {
				return callee.Object, pattern.Args[0].Name, pattern.Args[1].Name, true
			}
		case *ast.Ident:
			if callee.Name == "enumerate" && len(call.Args) == 1 {
				return call.Args[0], pattern.Args[0].Name, pattern.Args[1].Name, true
			}
		}
	}
	return nil, "", "", false
}

func elementTypeOfIndexable(container Type) (Type, bool) {
	switch typed := container.(type) {
	case *ViewType:
		return typed.Elem, true
	case *DArrayType:
		return typed.Elem, true
	}
	return nil, false
}
