package semantic

import (
	"slices"
	"strconv"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// typedSliceLengthTerm mirrors the unsigned clamp used to lower slices
// of arrays and typed views. Lowering compares both bounds as usize.
func (tr *smtTranslator) typedSliceLengthTerm(expr ast.Expr, env map[string]string) (string, bool) {
	if tr.a == nil {
		return "", false
	}
	expr = stripOptimizationParens(expr)
	original := expr
	if id, ok := expr.(*ast.Ident); ok {
		if tr.envBindsRoot(id, env) || tr.calleeBodyDepth != 0 {
			return "", false
		}
		init, ok := tr.a.immutableLocalSliceInit(id, true)
		if !ok {
			return "", false
		}
		expr = init
	}
	slice, ok := expr.(*ast.SliceExpr)
	if !ok || slice == nil {
		return "", false
	}
	if _, ok := stripRefForBounds(tr.a.exprType(slice)).(*ViewType); !ok {
		return "", false
	}
	var length string
	switch source := stripRefForBounds(tr.a.exprType(slice.Object)).(type) {
	case *ArrayType:
		if !source.HasConstSize || source.ConstSize < 0 {
			return "", false
		}
		length = smtInt(source.ConstSize)
	case *DArrayType, *ViewType:
		base := stripOptimizationParens(slice.Object)
		switch stripRefForBounds(tr.a.exprType(base)).(type) {
		case *DArrayType:
			// A captured view need not have the current length of its source. A slice
			// taken where it is used reads the length its source has there, whether the
			// source is a binding or a field of one.
			if original != slice || tr.calleeBodyDepth != 0 || tr.envBindsRoot(base, env) || !plainFieldPath(base) {
				return "", false
			}
		case *ViewType:
			// Only replay a captured slice from a named view. A projected
			// header can be replaced after the local captured its old length.
			if _, named := base.(*ast.Ident); !named && original != slice {
				return "", false
			}
		default:
			return "", false
		}
		if inner, nested := base.(*ast.SliceExpr); nested {
			length, ok = tr.typedSliceLengthTerm(inner, env)
			if !ok {
				return "", false
			}
		} else {
			length, ok = tr.arrayLenSymForAnyElem(base, env)
			if !ok {
				return "", false
			}
			tr.lenDecls[length] = true
		}
	default:
		return "", false
	}
	boundTerm := func(bound ast.Expr) (string, bool) {
		if !sideEffectFreeExpr(bound, 0) {
			return "", false
		}
		signed, bits, known := smtIntWidthSign(tr.a.exprType(bound))
		if !known || bits != 64 {
			return "", false
		}
		value, ok := tr.termEnv(bound, env)
		if ok && signed {
			// A negative index has a large unsigned bit pattern before
			// clamping. In particular, an end of -1 includes the last item.
			return smtModTerm(value, smtPow2(bits)), true
		}
		return value, ok
	}
	if slice.Start == nil && slice.End == nil {
		return length, true
	}
	var start, end string
	if slice.Start != nil {
		start, ok = boundTerm(slice.Start)
		if !ok {
			return "", false
		}
	}
	if slice.End != nil {
		end, ok = boundTerm(slice.End)
		if !ok {
			return "", false
		}
	}
	// Bind the input extent once. In a nested slice the extent may itself
	// be a slice term, so repeating it would grow the formula at each level.
	if slice.Start == nil {
		return "(let ((n " + length + ") (e " + end + ")) (ite (> e n) n e))", true
	}
	if slice.End == nil {
		return "(let ((n " + length + ") (s " + start + ")) (ite (> s n) 0 (- n s)))", true
	}
	return "(let ((n " + length + ") (s " + start + ") (e " + end + ")) " +
		"(let ((lo (ite (> s n) n s)) (hi (ite (> e n) n e))) " +
		"(ite (< hi lo) 0 (- hi lo))))", true
}

// A completed resize sets the owner header's count to the requested length.
// Record the equality only after a top-level evaluation, and only when the
// length expression still denotes the value evaluated before resizing.
func (a *Analyzer) recordDArrayResizeLength(expr ast.Expr) {
	if !a.smtEnabled || a.currentScope == nil {
		return
	}
	call, ok := unwrapToCall(expr)
	if !ok || len(call.Args) != 1 {
		return
	}
	method, ok := a.exprType(call.Func).(*FuncType)
	if !ok || method.Name != "darray.resize" {
		return
	}
	field, ok := stripParenExpr(call.Func).(*ast.FieldExpr)
	if !ok {
		return
	}
	receiver, ok := stripParenExpr(field.Object).(*ast.Ident)
	if !ok {
		return
	}
	owner, ok := a.currentScope.Lookup(receiver.Name)
	if !ok || owner.Kind != SymbolLocal {
		return
	}
	if _, ok := owner.Type.(*DArrayType); !ok {
		return
	}
	length := call.Args[0]
	if !a.forRangeBoundStable(length, 0) || !SameType(a.exprType(length), a.namedTypes["usize"]) {
		return
	}
	for _, name := range exprIdentNames(length) {
		if symbol, found := a.currentScope.Lookup(name); found {
			switch symbol.Type.(type) {
			case *DArrayType, *RefType:
				return
			}
		}
	}
	count := &ast.FieldExpr{Position: receiver.Pos(), Object: receiver, Field: "count"}
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: call.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: length})
}

// A dynamic array declared from a list literal or an unfiltered map over a view or
// dynamic array has as many elements as the literal or source. The source
// must be storage whose length is fixed while its binding is in scope.
func (a *Analyzer) recordComprehensionLength(decl *ast.VarDeclStmt, sym *Symbol) {
	if !a.smtEnabled || decl.Value == nil || decl.Name == "_" {
		return
	}
	if _, array := sym.Type.(*DArrayType); !array {
		return
	}
	if literal, ok := decl.Value.(*ast.ListLitExpr); ok {
		a.recordListLiteralLength(decl, literal)
		return
	}
	comp, ok := decl.Value.(*ast.ListComprehensionExpr)
	if !ok || comp.More || comp.Key != nil || comp.Set || len(comp.ProtocolLoop) != 0 || comp.Owner != nil {
		return
	}
	// Exclude control transfers from per-item bindings or value blocks.
	if len(comp.Bindings) != 0 || !ghostInitIsErasureSafe(comp.Value) {
		return
	}
	result := &ast.Ident{Position: decl.Pos(), Name: decl.Name}
	count := &ast.FieldExpr{Position: decl.Pos(), Object: result, Field: "count"}
	if comp.RangeEnd != nil {
		a.recordRangeComprehensionLength(decl, comp, count)
		return
	}
	source := stripOptimizationParens(comp.Source)
	field := "len"
	switch stripRefForBounds(a.exprType(source)).(type) {
	case *ViewType:
	case *DArrayType:
		field = "count"
	default:
		return
	}
	if slices.Contains(exprIdentNames(source), decl.Name) || !a.stableStoragePath(source, 0) {
		return
	}
	length := &ast.FieldExpr{Position: source.Pos(), Object: source, Field: field}
	full := &ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: length}
	if comp.Filter == nil {
		a.recordSMTAssertFact(full)
		return
	}
	// A fixed Boolean parameter selects either every element or none.
	// A loop binder with the same spelling denotes a different value.
	flag, ok := stripOptimizationParens(comp.Filter).(*ast.Ident)
	if !ok || flag.Name == comp.Name || flag.Name == comp.SecondName || flag.Name == decl.Name {
		return
	}
	param, found := a.currentScope.Lookup(flag.Name)
	if !found || param.Kind != SymbolParam || param.Node != a.currentFuncDecl || symbolRootMutable(param) || !IsBoolType(param.Type) {
		return
	}
	empty := &ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: &ast.IntLit{Position: decl.Pos(), Value: "0"}}
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_OR, Left: smtFactExprForCondition(flag, false), Right: full})
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_OR, Left: flag, Right: empty})
}

// A list literal without spreads builds one element per entry, so a dynamic array
// declared from `[a, b]` has count 2 and one declared from `[]` has count 0.
func (a *Analyzer) recordListLiteralLength(decl *ast.VarDeclStmt, literal *ast.ListLitExpr) {
	if literal.Brace || literal.Owner != nil || slices.Contains(literal.Spreads, true) {
		return
	}
	for _, element := range literal.Elems {
		if !ghostInitIsErasureSafe(element) {
			return
		}
	}
	result := &ast.Ident{Position: decl.Pos(), Name: decl.Name}
	count := &ast.FieldExpr{Position: decl.Pos(), Object: result, Field: "count"}
	length := &ast.IntLit{Position: decl.Pos(), Value: strconv.Itoa(len(literal.Elems))}
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: length})
}

// A zero-based half-open range appends once per index. Its upper bound
// is evaluated before binding the result and must still mean the same
// thing here. A signed negative bound produces an empty array.
func (a *Analyzer) recordRangeComprehensionLength(decl *ast.VarDeclStmt, comp *ast.ListComprehensionExpr, count ast.Expr) {
	if comp.RangeOp != lexer.TOKEN_RANGE_LT || comp.RangeStep != nil || comp.Filter != nil || comp.Parallel {
		return
	}
	zero, literal := stripOptimizationParens(comp.Source).(*ast.IntLit)
	if !literal || zero.Value != "0" {
		return
	}
	end := comp.RangeEnd
	if slices.Contains(exprIdentNames(end), decl.Name) || !a.forRangeBoundStable(end, 0) || !ghostInitIsErasureSafe(end) {
		return
	}
	endType := a.exprType(end)
	signed, bits, ok := smtIntWidthSign(endType)
	if !ok || bits > 64 || !SameType(endType, CommonNumericType(a.exprType(comp.Source), endType)) {
		return
	}
	full := &ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: end}
	if !signed {
		a.recordSMTAssertFact(full)
		return
	}
	negative := &ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_LT, Left: end, Right: zero}
	empty := &ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_EQEQ, Left: count, Right: zero}
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_OR, Left: negative, Right: full})
	a.recordSMTAssertFact(&ast.BinaryExpr{Position: decl.Pos(), Op: lexer.TOKEN_OR, Left: smtFactExprForCondition(negative, false), Right: empty})
}

// plainFieldPath reports a binding or a chain of plain field reads from one.
func plainFieldPath(expr ast.Expr) bool {
	switch path := stripOptimizationParens(expr).(type) {
	case *ast.Ident:
		return path != nil
	case *ast.FieldExpr:
		return path != nil && !path.Safe && plainFieldPath(path.Object)
	}
	return false
}
