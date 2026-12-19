//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"fmt"
	"unsafe"
)

func (s *functionState) emitStringViewStaticLiteralEqual(viewExpr ast.Expr, viewType semantic.Type, literalExpr ast.Expr, literalText string) (llvm.ValueRef, error) {
	// Through a REFERENCE (`found: mutable sview&`, e.g. `dict.get(...) is existing`),
	// emitExpr yields the POINTER rather than the StringView aggregate, and the
	// ExtractValue below then ran on a pointer and took LLVM down with a SIGSEGV inside
	// cgo -- a compiler crash, not a diagnostic. emitStringCompareOperandValue already
	// knows how to load a view through a ref; the general runtime string-compare path
	// uses it, and this static-literal fast path must use the same coercion. The non-ref
	// path is unchanged.
	viewValue, err := s.emitStringCompareOperandValue(viewExpr, viewType)
	if err != nil {
		return nil, err
	}
	return s.emitStringViewValueStaticLiteralEqual(viewValue, literalExpr, literalText)
}

// emitStringViewValueStaticLiteralEqual lowers the literal comparison from an
// already evaluated view value. Match scrutinees use this form so a call or
// other effectful expression is never emitted a second time for each arm.
func (s *functionState) emitStringViewValueStaticLiteralEqual(viewValue llvm.ValueRef, literalExpr ast.Expr, literalText string) (llvm.ValueRef, error) {
	viewData := llvm.BuildExtractValue(s.builder, viewValue, 0, cStringFree("svlit.data"))
	viewLen := llvm.BuildExtractValue(s.builder, viewValue, 1, cStringFree("svlit.len"))
	literalLen := len([]byte(literalText))
	lenLLVMType, err := s.g.lowerBuiltin("i64")
	if err != nil {
		return nil, err
	}
	lenValue := llvm.ConstInt(lenLLVMType, llvm.UnsignedLongLong(literalLen), 0)
	lenEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), viewLen, lenValue, cStringFree("svlit.len.eq"))
	if literalLen == 0 {
		return lenEqual, nil
	}
	// The source-level carrier may be malformed by unsafe code, a foreign
	// boundary, or corrupted storage. Even though ordinary sview constructors
	// produce a valid pointer for a positive length, this specialization must
	// preserve the runtime helper's null guard before it reaches byte loads or
	// memcmp. The pointer comparison itself is safe; the branch below keeps all
	// memory reads control-dependent on both the length and non-null checks.
	viewDataNonNull := llvm.BuildICmp(
		s.builder,
		llvm.IntPredicate(llvm.IntNE),
		viewData,
		llvm.ConstNull(llvm.TypeOf(viewData)),
		cStringFree("svlit.data.nonnull"),
	)
	compareAllowed := llvm.BuildAnd(s.builder, lenEqual, viewDataNonNull, cStringFree("svlit.valid"))

	entryBlock := llvm.GetInsertBlock(s.builder)
	compareBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("svlit.compare"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("svlit.merge"))
	llvm.BuildCondBr(s.builder, compareAllowed, compareBB, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, compareBB)
	var compareValue llvm.ValueRef
	if literalLen <= 8 {
		compareValue, err = s.emitStringViewLiteralBytesEqual(viewData, literalText)
	} else {
		literalValue, _, emitErr := s.emitExpr(literalExpr, nil)
		if emitErr != nil {
			return nil, emitErr
		}
		compareValue, err = s.emitMemcmpEqual(viewData, literalValue, literalLen)
	}
	if err != nil {
		return nil, err
	}
	compareEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	boolType := llvm.Int1TypeInContext(s.g.context)
	phi := llvm.BuildPhi(s.builder, boolType, cStringFree("svlit.eq"))
	falseValue := llvm.ConstInt(boolType, 0, 0)
	values := []llvm.ValueRef{falseValue, compareValue}
	blocks := []llvm.BlockRef{entryBlock, compareEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return phi, nil
}
func (s *functionState) emitCStrStaticLiteralEqual(textExpr ast.Expr, textType semantic.Type, literalExpr ast.Expr, literalText string) (llvm.ValueRef, error) {
	if classifyRuntimeStringCompareKind(textType) != runtimeStringCompareCStr {
		return nil, fmt.Errorf("cstr literal specialization requires cstr operand")
	}
	lenType := s.g.namedType("i64")
	var (
		textData llvm.ValueRef
		textLen  llvm.ValueRef
		err      error
	)
	if baseExpr, baseType, start, end, ok := s.constantCStrSliceCall(textExpr); ok {
		textData, textLen, err = s.emitConstantClampedStringSliceOperand(baseExpr, baseType, start, end, "cstrlit.slice")
		if err != nil {
			return nil, err
		}
	} else {
		textValue, _, err := s.emitExpr(textExpr, textType)
		if err != nil {
			return nil, err
		}
		textData = textValue
		textLen, err = s.emitRuntimeStringLengthValue(textValue, textType, lenType, "cstrlit.len")
		if err != nil {
			return nil, err
		}
	}
	literalLen := len([]byte(literalText))
	lenLLVMType, err := s.g.lowerBuiltin("i64")
	if err != nil {
		return nil, err
	}
	lenValue := llvm.ConstInt(lenLLVMType, llvm.UnsignedLongLong(literalLen), 0)
	lenEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), textLen, lenValue, cStringFree("cstrlit.len.eq"))
	if literalLen == 0 {
		return lenEqual, nil
	}

	entryBlock := llvm.GetInsertBlock(s.builder)
	compareBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cstrlit.compare"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("cstrlit.merge"))
	llvm.BuildCondBr(s.builder, lenEqual, compareBB, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, compareBB)
	var compareValue llvm.ValueRef
	if literalLen <= 8 {
		compareValue, err = s.emitStringViewLiteralBytesEqual(textData, literalText)
	} else {
		literalValue, _, emitErr := s.emitExpr(literalExpr, nil)
		if emitErr != nil {
			return nil, emitErr
		}
		compareValue, err = s.emitMemcmpEqual(textData, literalValue, literalLen)
	}
	if err != nil {
		return nil, err
	}
	compareEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	boolType := llvm.Int1TypeInContext(s.g.context)
	phi := llvm.BuildPhi(s.builder, boolType, cStringFree("cstrlit.eq"))
	falseValue := llvm.ConstInt(boolType, 0, 0)
	values := []llvm.ValueRef{falseValue, compareValue}
	blocks := []llvm.BlockRef{entryBlock, compareEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return phi, nil
}
func (s *functionState) emitStringViewLiteralBytesEqual(viewData llvm.ValueRef, literalText string) (llvm.ValueRef, error) {
	boolType := llvm.Int1TypeInContext(s.g.context)
	byteType := llvm.Int8TypeInContext(s.g.context)
	indexType, err := s.g.lowerBuiltin("usize")
	if err != nil {
		return nil, err
	}
	if err := s.g.ensureTargetMachine(); err != nil {
		return nil, err
	}
	littleEndian := llvm.ByteOrder(s.g.targetData) == llvm.LittleEndian
	result := llvm.ConstInt(boolType, 1, 0)
	// The caller has checked the length (and a nonempty view's pointer).
	// Load only complete chunks within those bytes, with alignment 1: views
	// need not be word-aligned and the last byte may precede a guard page.
	for offset := 0; offset < len(literalText); {
		width := 8
		for width > len(literalText)-offset {
			width /= 2
		}
		var word uint64
		for j := 0; j < width; j++ {
			shift := j
			if !littleEndian {
				shift = width - 1 - j
			}
			word |= uint64(literalText[offset+j]) << (8 * shift)
		}
		indexValue := llvm.ConstInt(indexType, llvm.UnsignedLongLong(offset), 0)
		indices := []llvm.ValueRef{indexValue}
		ptr := llvm.BuildGEP2(s.builder, byteType, viewData, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("svlit.chunk.ptr"))
		chunkType := llvm.IntTypeInContext(s.g.context, llvm.Unsigned(width*8))
		value := llvm.BuildLoad2(s.builder, chunkType, ptr, cStringFree("svlit.chunk"))
		llvm.SetAlignment(value, 1)
		literalValue := llvm.ConstInt(chunkType, llvm.UnsignedLongLong(word), 0)
		equal := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), value, literalValue, cStringFree("svlit.chunk.eq"))
		result = llvm.BuildAnd(s.builder, result, equal, cStringFree("svlit.bytes.and"))
		offset += width
	}
	return result, nil
}
func (s *functionState) emitMemcmpEqual(left llvm.ValueRef, right llvm.ValueRef, length int) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	lengthValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(length), 0)
	return s.emitMemcmpEqualValue(left, right, lengthValue, "svlit.memcmp", false)
}
func (s *functionState) emitMemcmpEqualValue(left llvm.ValueRef, right llvm.ValueRef, lengthValue llvm.ValueRef, callName string, noAliasArgs bool) (llvm.ValueRef, error) {
	voidType := s.g.namedType("void")
	usizeType := s.g.namedType("usize")
	// libc's memcmp returns C int (i32); Elisa's `int` is 64-bit and conflicts
	// with the standard-library extern on ABI-correct Stage1 sources.
	intType := s.g.namedType("i32")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	helperType := &semantic.FuncType{
		Name:   "memcmp",
		Params: []semantic.Type{voidRefType, voidRefType, usizeType},
		Return: intType,
	}
	callee, err := s.g.ensureFunctionDeclared("memcmp", helperType)
	if err != nil {
		return nil, err
	}
	llvmFnType, err := s.g.lowerFunctionType(helperType)
	if err != nil {
		return nil, err
	}
	call := s.buildCall(llvmFnType, callee, []llvm.ValueRef{left, right, lengthValue}, callName)
	if noAliasArgs {
		s.addCallSiteEnumAttribute(call, llvm.Unsigned(1), "noalias")
		s.addCallSiteEnumAttribute(call, llvm.Unsigned(2), "noalias")
	}
	intLLVMType, err := s.g.lowerType(intType)
	if err != nil {
		return nil, err
	}
	zero := llvm.ConstInt(intLLVMType, 0, 0)
	return llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), call, zero, cStringFree(callName+".eq")), nil
}
func (s *functionState) staticCStringLiteral(expr ast.Expr) (string, bool) {
	switch n := expr.(type) {
	case *ast.StringLit:
		return n.Value, true
	case *ast.ParenExpr:
		return s.staticCStringLiteral(n.Inner)
	case *ast.CastExpr:
		return s.staticCStringLiteral(n.Operand)
	case *ast.Ident:
		value, ok := s.g.constValue(n.Name)
		if !ok || value.Kind != semantic.ConstString {
			return "", false
		}
		return value.String, true
	default:
		return "", false
	}
}
func (s *functionState) emitLogicalExpr(expr *ast.BinaryExpr) (llvm.ValueRef, semantic.Type, error) {
	if expr.Op == lexer.TOKEN_AND && s.conditionTestsPattern(expr.Left) {
		return s.emitPatternAndValue(expr)
	}
	left, _, err := s.emitExpr(expr.Left, s.g.namedType("bool"))
	if err != nil {
		return nil, nil, err
	}
	parentBlock := llvm.GetInsertBlock(s.builder)
	rhsName := cString("logic.rhs")
	defer llvm.Free(unsafe.Pointer(rhsName))
	rhsBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, rhsName)
	mergeName := cString("logic.end")
	defer llvm.Free(unsafe.Pointer(mergeName))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, mergeName)

	if expr.Op == lexer.TOKEN_AND {
		llvm.BuildCondBr(s.builder, left, rhsBB, mergeBB)
	} else {
		llvm.BuildCondBr(s.builder, left, mergeBB, rhsBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, rhsBB)
	right, _, err := s.emitExpr(expr.Right, s.g.namedType("bool"))
	if err != nil {
		return nil, nil, err
	}
	rhsEnd := llvm.GetInsertBlock(s.builder)
	if llvm.GetBasicBlockTerminator(rhsEnd) == nil {
		llvm.BuildBr(s.builder, mergeBB)
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	phi := llvm.BuildPhi(s.builder, llvm.Int1TypeInContext(s.g.context), cStringFree("logicphi"))
	fallback := llvm.ConstInt(llvm.Int1TypeInContext(s.g.context), 0, 0)
	if expr.Op == lexer.TOKEN_OR {
		fallback = llvm.ConstInt(llvm.Int1TypeInContext(s.g.context), 1, 0)
	}
	values := []llvm.ValueRef{fallback, right}
	blocks := []llvm.BlockRef{parentBlock, rhsEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return phi, s.g.namedType("bool"), nil
}

// emitPatternAndValue lowers `left and right` as a value where left tests a pattern: the right
// operand runs only where the pattern matched, in a scope that holds what it bound. The pattern
// test may leave through several blocks, so the result goes through a slot.
func (s *functionState) emitPatternAndValue(expr *ast.BinaryExpr) (llvm.ValueRef, semantic.Type, error) {
	boolType := s.g.namedType("bool")
	result, err := s.createEntryAlloca("logic.result", boolType)
	if err != nil {
		return nil, nil, err
	}
	llvm.BuildStore(s.builder, llvm.ConstInt(llvm.Int1TypeInContext(s.g.context), 0, 0), result)
	rhsBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("logic.matched"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("logic.end"))
	s.pushScope()
	if err := s.emitConditionBranchWithBindings(expr.Left, rhsBB, mergeBB, ast.BranchHintNone); err != nil {
		s.popScope()
		return nil, nil, err
	}
	llvm.PositionBuilderAtEnd(s.builder, rhsBB)
	right, _, err := s.emitExpr(expr.Right, boolType)
	s.popScope()
	if err != nil {
		return nil, nil, err
	}
	llvm.BuildStore(s.builder, right, result)
	if llvm.GetBasicBlockTerminator(llvm.GetInsertBlock(s.builder)) == nil {
		llvm.BuildBr(s.builder, mergeBB)
	}
	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	return llvm.BuildLoad2(s.builder, llvm.Int1TypeInContext(s.g.context), result, cStringFree("logic.value")), boolType, nil
}

func (s *functionState) emitUnaryExpr(expr *ast.UnaryExpr) (llvm.ValueRef, semantic.Type, error) {
	if expr == nil || expr.Operand == nil {
		pos := lexer.Pos{}
		op := lexer.TokenKind(0)
		if expr != nil {
			pos = expr.Pos()
			op = expr.Op
		}
		return nil, nil, fmt.Errorf("cannot emit unary expression %s with nil operand at %s", lexer.TokenName(op), pos)
	}
	// Overloaded unary operator (`-x` on a user type): emit the analyzer's desugared `T.__neg__(x)`.
	if expr.LoweredCall != nil {
		return s.emitExpr(expr.LoweredCall, s.exprType(expr))
	}
	operandType := s.exprType(expr.Operand)
	value, _, err := s.emitExpr(expr.Operand, operandType)
	if err != nil {
		return nil, nil, err
	}
	resultType := s.exprType(expr)
	switch expr.Op {
	case lexer.TOKEN_NOT:
		return llvm.BuildNot(s.builder, value, cStringFree("nottmp")), resultType, nil
	case lexer.TOKEN_MINUS:
		if isFloatType(operandType) {
			return llvm.BuildFNeg(s.builder, value, cStringFree("negtmp")), resultType, nil
		}
		return llvm.BuildNeg(s.builder, value, cStringFree("negtmp")), resultType, nil
	case lexer.TOKEN_TILDE:
		return llvm.BuildNot(s.builder, value, cStringFree("invt")), resultType, nil
	case lexer.TOKEN_BANG:
		return value, resultType, nil
	default:
		return nil, nil, fmt.Errorf("unsupported unary operator %s", lexer.TokenName(expr.Op))
	}
}
