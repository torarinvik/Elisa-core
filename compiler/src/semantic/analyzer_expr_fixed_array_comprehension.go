package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
	"math"
)

// A comprehension that fills a fixed-size array.
//
// Where a fixed-size array `T[N]` is expected, `[value for index in start..<end]` whose
// bounds are compile-time integers makes the N values of the array directly, with no region
// and no dynamic array in between. It fills `T[N]` when the range has exactly N values and is
// refused otherwise ("array comprehension expects 5 elements, got 4"). Every other
// comprehension, one over a range whose length is known only at run time among them, still
// builds a `darray`, which a fixed-size array does not take.

// fixedArrayComprehensionTarget is the fixed-size array an expected type names, where its
// length is a compile-time constant.
func fixedArrayComprehensionTarget(expected Type) (*ArrayType, bool) {
	arrayType, ok := StripAggregateStateType(expected).(*ArrayType)
	if !ok || arrayType == nil || !arrayType.HasConstSize {
		return nil, false
	}
	return arrayType, true
}

// fixedArrayComprehensionShape reports whether the comprehension can fill a fixed-size array:
// a single binder over a `start..<end` range, with no step, filter, head bindings, owner,
// key, set braces or `by par`.
func fixedArrayComprehensionShape(expr *ast.ListComprehensionExpr) bool {
	return !expr.More && expr.RangeEnd != nil && expr.RangeStep == nil && expr.RangeOp == lexer.TOKEN_RANGE_LT &&
		expr.Filter == nil && len(expr.Bindings) == 0 && expr.Owner == nil && expr.Key == nil &&
		!expr.Set && !expr.Parallel && expr.SecondName == ""
}

// fixedArrayComprehensionLength is the number of values `start..<end` makes, where both bounds
// are compile-time integers. A range whose end is not past its start makes none.
func (a *Analyzer) fixedArrayComprehensionLength(expr *ast.ListComprehensionExpr) (int64, bool) {
	start, ok := a.evalConstExpr(expr.Source)
	if !ok || start.Kind != ConstInt {
		return 0, false
	}
	end, ok := a.evalConstExpr(expr.RangeEnd)
	if !ok || end.Kind != ConstInt {
		return 0, false
	}
	if end.Int <= start.Int {
		return 0, true
	}
	// A length past the largest i64 is no array's length.
	if start.Int < 0 && end.Int > math.MaxInt64+start.Int {
		return 0, false
	}
	return end.Int - start.Int, true
}

// analyzeFixedArrayComprehension types a comprehension that fills the fixed-size array
// `target`, and reports false for one that does not have that shape or whose range length is
// not a compile-time constant: that one builds a darray as before.
func (a *Analyzer) analyzeFixedArrayComprehension(expr *ast.ListComprehensionExpr, target *ArrayType) (Type, bool) {
	if !fixedArrayComprehensionShape(expr) {
		return nil, false
	}
	length, ok := a.fixedArrayComprehensionLength(expr)
	if !ok {
		return nil, false
	}
	startType := a.analyzeExpr(expr.Source)
	endType := a.analyzeExpr(expr.RangeEnd)
	a.checkRangeLiterals(expr.Source, startType, expr.RangeEnd, endType)
	indexType := CommonNumericType(startType, endType)
	if !IsIntegralType(indexType) {
		a.errorf(expr.Pos(), "list comprehension range requires integral bounds, got %s and %s", startType, endType)
		indexType = invalidType
	}
	loopScope := NewScope(a.currentScope)
	a.defineLocalInScope(loopScope, &Symbol{Name: expr.Name, Kind: SymbolLocal, Type: indexType, Node: expr, Mutable: false}, expr.Pos())
	a.recordComprehensionRangeFacts(expr, loopScope, indexType)
	// The value runs once per element: a value declared outside that it consumes is consumed
	// on every iteration.
	entryAffine := a.cloneAffineValueStates()
	outerScope := a.currentScope
	a.currentScope = loopScope
	valueType := a.analyzeValueExpr(expr.Value, target.Elem)
	a.currentScope = outerScope
	if !AssignableTo(target.Elem, valueType) {
		a.errorf(expr.Value.Pos(), "list comprehension element expects %s, got %s", target.Elem, valueType)
	}
	a.consumeAffineValueExpr(expr.Value, target.Elem, "move into list comprehension element")
	a.checkLoopRepeatedConsume(entryAffine, a.currentAffineValues, outerScope, expr.Pos())
	if length != target.ConstSize {
		a.errorf(expr.Pos(), "array comprehension expects %d elements, got %d", target.ConstSize, length)
	}
	a.exprTypes[expr] = target
	return target, true
}
