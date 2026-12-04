//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"fmt"
)

// emitFixedArrayComprehension lowers a comprehension the analyzer typed as the fixed-size array
// `target`, `[value for index in start..<end]` with compile-time bounds, into
//
//	{ result: mutable T[N] = zeroed;  for index in start..<end: result[index - start] <- value;  result }
//
// The analyzer checked that the range has exactly N values, so every store is in bounds. The
// bounds are compile-time constants, so reading `start` once more for the index is free of
// side effects.
func (s *functionState) emitFixedArrayComprehension(expr *ast.ListComprehensionExpr, target *semantic.ArrayType) (llvm.ValueRef, semantic.Type, error) {
	if s.g == nil || s.g.result == nil || !s.g.semanticReadView().HasOwnExprTypesMap() {
		return nil, nil, fmt.Errorf("a comprehension that fills %s needs the analyzer's expression types", target)
	}
	rangeType := s.exprType(expr.RangeEnd)
	if rangeType == nil {
		rangeType = s.exprType(expr.Source)
	}
	if rangeType == nil {
		return nil, nil, fmt.Errorf("the range of a comprehension that fills %s has no type", target)
	}
	// The synthesized nodes have no analyzed types of their own.
	typed := func(node ast.Expr, nodeType semantic.Type) ast.Expr {
		s.g.setResultExprType(node, nodeType)
		return node
	}
	position := expr.Position
	resultName := s.g.nextSyntheticName("array.comp.result.")
	resultIdent := &ast.Ident{Position: position, Name: resultName}
	// The index reads the loop variable, so a `_` binder gets a name the value never uses.
	loopName := expr.Name
	if loopName == "_" {
		loopName = s.g.nextSyntheticName("array.comp.i.")
	}
	resultDecl := &ast.VarDeclStmt{Position: position, Name: resultName, Mutable: true, Value: typed(&ast.ZeroedLit{Position: position}, target)}
	loopValue := typed(&ast.Ident{Position: position, Name: loopName}, rangeType)
	slot := typed(&ast.BinaryExpr{Position: position, Op: lexer.TOKEN_MINUS, Left: loopValue, Right: expr.Source}, rangeType)
	resultSlot := &ast.IndexExpr{Position: position, Object: resultIdent, Index: slot}
	if s.g.semanticReadView().HasOwnIndexBoundsProvenMap() {
		s.g.setResultIndexBoundsProven(resultSlot, true)
	}
	loop := &ast.ForStmt{
		Position: position,
		Name:     loopName,
		Start:    expr.Source,
		End:      expr.RangeEnd,
		Op:       lexer.TOKEN_RANGE_LT,
		Body:     []ast.Stmt{&ast.AssignStmt{Position: position, Target: resultSlot, Value: expr.Value}},
	}
	block := &ast.ExprBlock{Position: position, Stmts: []ast.Stmt{resultDecl, loop}, Value: resultIdent}
	return s.emitExprBlock(block, target)
}
