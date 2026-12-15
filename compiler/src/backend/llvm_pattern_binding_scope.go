//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
)

// The names a pattern binds are new bindings, which may shadow an outer local (docs/119
// §2.2). Each construct that tests a pattern therefore opens a scope for the names before
// the test and closes it where they stop being visible. The test itself declares them, so
// the value under test is evaluated while the outer names are still the visible ones.

// bindPatternName stores value under a name that a pattern binds. The name gets storage of
// its own, unless the innermost scope already declared a pattern slot for it.
func (s *functionState) bindPatternName(name string, value llvm.ValueRef, typ semantic.Type) error {
	if slot, ok := s.patternSlot(name); ok && semantic.SameType(slot.typ, typ) {
		return s.storeValue(slot.ptr, value, typ, name)
	}
	alloca, err := s.createEntryAlloca(name, typ)
	if err != nil {
		return err
	}
	if err := s.storeValue(alloca, value, typ, name); err != nil {
		return err
	}
	s.defineBinding(name, valueBinding{ptr: alloca, typ: typ})
	return nil
}

// declarePatternSlot declares one storage slot that several alternatives of a pattern fill.
func (s *functionState) declarePatternSlot(name string, typ semantic.Type, label string) error {
	alloca, err := s.createEntryAlloca(name+label, typ)
	if err != nil {
		return err
	}
	s.defineBinding(name, valueBinding{ptr: alloca, typ: typ, patternSlot: true})
	return nil
}

// patternSlot finds a slot that declarePatternSlot made in the innermost scope. A binding
// further out, or an ordinary local of the same scope, is a different variable.
func (s *functionState) patternSlot(name string) (valueBinding, bool) {
	binding, ok := s.innermostBinding(name)
	return binding, ok && binding.patternSlot
}

func (s *functionState) innermostBinding(name string) (valueBinding, bool) {
	if s.scope == nil {
		return valueBinding{}, false
	}
	if s.scope.bindingName == name {
		return s.scope.binding, true
	}
	binding, ok := s.scope.bindings[name]
	return binding, ok
}

// conditionTestsPattern reports whether a condition contains a test that can bind names.
// Such a condition is lowered by emitConditionBranchWithBindings, which scopes them.
func (s *functionState) conditionTestsPattern(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return s.conditionTestsPattern(n.Inner)
	case *ast.OptionalBindExpr:
		return true
	case *ast.UnaryExpr:
		return n.Op == lexer.TOKEN_NOT && s.conditionTestsPattern(n.Operand)
	case *ast.BinaryExpr:
		switch n.Op {
		case lexer.TOKEN_AND, lexer.TOKEN_OR:
			return s.conditionTestsPattern(n.Left) || s.conditionTestsPattern(n.Right)
		case lexer.TOKEN_IS:
			if _, aliased := n.Right.(*ast.IsAliasExpr); aliased {
				return true
			}
			_, _, ok := s.directConditionPattern(n)
			return ok
		}
	}
	return false
}

// emitOrConditionBranch lowers `left or right`. Either side may have matched, so each binds
// its names in a scope of its own. Only the names that both sides bind outlive the
// condition; the side that matched copies them into shared storage.
func (s *functionState) emitOrConditionBranch(expr *ast.BinaryExpr, trueBB, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	shared, err := s.collectTruthyConditionBindings(expr)
	if err != nil {
		return err
	}
	slots := make([]valueBinding, len(shared))
	for i, info := range shared {
		alloca, err := s.createEntryAlloca(info.name+".cond", info.typ)
		if err != nil {
			return err
		}
		slots[i] = valueBinding{ptr: alloca, typ: info.typ}
	}
	rhsBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cond.or.rhs"))
	if err := s.emitOrConditionSide(expr.Left, shared, slots, trueBB, rhsBB, hint); err != nil {
		return err
	}
	llvm.PositionBuilderAtEnd(s.builder, rhsBB)
	if err := s.emitOrConditionSide(expr.Right, shared, slots, trueBB, falseBB, ast.BranchHintNone); err != nil {
		return err
	}
	for i, info := range shared {
		s.defineBinding(info.name, slots[i])
	}
	return nil
}

func (s *functionState) emitOrConditionSide(side ast.Expr, shared []conditionBindingInfo, slots []valueBinding, trueBB, falseBB llvm.BlockRef, hint ast.BranchHint) error {
	s.pushScope()
	defer s.popScope()
	if len(shared) == 0 {
		return s.emitConditionBranchWithBindings(side, trueBB, falseBB, hint)
	}
	matchedBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cond.or.matched"))
	if err := s.emitConditionBranchWithBindings(side, matchedBB, falseBB, hint); err != nil {
		return err
	}
	llvm.PositionBuilderAtEnd(s.builder, matchedBB)
	for i, info := range shared {
		bound, ok := s.innermostBinding(info.name)
		if !ok {
			continue
		}
		value, err := s.loadValue(bound.ptr, info.typ, info.name)
		if err != nil {
			return err
		}
		if err := s.storeValue(slots[i].ptr, value, info.typ, info.name); err != nil {
			return err
		}
	}
	llvm.BuildBr(s.builder, trueBB)
	return nil
}
