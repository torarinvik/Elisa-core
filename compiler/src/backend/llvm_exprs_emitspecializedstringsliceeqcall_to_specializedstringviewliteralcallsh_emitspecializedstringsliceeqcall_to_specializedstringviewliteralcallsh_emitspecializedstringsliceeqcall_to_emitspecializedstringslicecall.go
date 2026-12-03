//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"unsafe"
)

func (s *functionState) emitSpecializedStringSliceEqCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok || ident.Name != "ctx_string_slice_eq" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 4 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	leftExpr := expr.Args[0]
	leftType := s.exprType(leftExpr)
	if classifyRuntimeStringCompareKind(leftType) != runtimeStringCompareCStr {
		return nil, nil, false, nil
	}
	start, ok := s.staticIntLiteral(expr.Args[1])
	if !ok || start < 0 {
		return nil, nil, false, nil
	}
	end, ok := s.staticIntLiteral(expr.Args[2])
	if !ok || end < start {
		return nil, nil, false, nil
	}
	rightExpr := expr.Args[3]
	rightType := s.exprType(rightExpr)
	if classifyRuntimeStringCompareKind(rightType) != runtimeStringCompareCStr {
		return nil, nil, false, nil
	}
	intType := s.g.namedType("int")
	intLLVMType, err := s.g.lowerType(intType)
	if err != nil {
		return nil, nil, true, err
	}
	leftData, leftSliceLen, err := s.emitConstantClampedStringSliceOperand(leftExpr, leftType, start, end, "strsliceeq.left")
	if err != nil {
		return nil, nil, true, err
	}
	rightData, rightLen, rightLenType, rightKind, err := s.emitRuntimeStringCompareOperand(rightExpr, rightType)
	if err != nil {
		return nil, nil, true, err
	}
	if rightKind != runtimeStringCompareCStr || rightLen == nil || rightLenType == nil {
		return nil, nil, false, nil
	}
	rightLenI64, err := s.coerceValue(rightLen, rightLenType, s.g.namedType("i64"))
	if err != nil {
		return nil, nil, true, err
	}
	lenEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftSliceLen, rightLenI64, cStringFree("strsliceeq.len.eq"))
	sliceZero := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftSliceLen, llvm.ConstInt(llvm.Int64TypeInContext(s.g.context), 0, 0), cStringFree("strsliceeq.len.zero"))
	dataEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftData, rightData, cStringFree("strsliceeq.data.eq"))
	usizeType := s.g.namedType("usize")
	lenValue, err := s.coerceValue(leftSliceLen, s.g.namedType("i64"), usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	entryBlock := llvm.GetInsertBlock(s.builder)
	zeroBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceeq.zero"))
	nonZeroBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceeq.nonzero"))
	sameBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceeq.same"))
	memcmpBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceeq.memcmp"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceeq.merge"))
	llvm.BuildCondBr(s.builder, lenEqual, zeroBB, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, zeroBB)
	zeroEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildCondBr(s.builder, sliceZero, mergeBB, nonZeroBB)

	llvm.PositionBuilderAtEnd(s.builder, nonZeroBB)
	llvm.BuildCondBr(s.builder, dataEqual, sameBB, memcmpBB)

	llvm.PositionBuilderAtEnd(s.builder, sameBB)
	sameEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, memcmpBB)
	disjoint := s.g.semanticReadView().ExprsAreDisjoint(leftExpr, rightExpr)
	cmp, err := s.emitMemcmpEqualValue(leftData, rightData, lenValue, "strsliceeq.memcmp", disjoint)
	if err != nil {
		return nil, nil, true, err
	}
	memcmpEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	boolType := llvm.Int1TypeInContext(s.g.context)
	phi := llvm.BuildPhi(s.builder, boolType, cStringFree("strsliceeq.result"))
	falseValue := llvm.ConstInt(boolType, 0, 0)
	trueValue := llvm.ConstInt(boolType, 1, 0)
	values := []llvm.ValueRef{falseValue, trueValue, trueValue, cmp}
	blocks := []llvm.BlockRef{entryBlock, zeroEnd, sameEnd, memcmpEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return llvm.BuildZExt(s.builder, phi, intLLVMType, cStringFree("strsliceeq.int")), intType, true, nil
}
func (s *functionState) emitSpecializedStringSlicesEqCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok || ident.Name != "ctx_string_slices_eq" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 6 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	leftExpr := expr.Args[0]
	leftStartExpr := expr.Args[1]
	leftEndExpr := expr.Args[2]
	rightExpr := expr.Args[3]
	rightStartExpr := expr.Args[4]
	rightEndExpr := expr.Args[5]
	leftType := s.exprType(leftExpr)
	rightType := s.exprType(rightExpr)
	if classifyRuntimeStringCompareKind(leftType) != runtimeStringCompareCStr || classifyRuntimeStringCompareKind(rightType) != runtimeStringCompareCStr {
		return nil, nil, false, nil
	}
	leftStart, ok := s.staticIntLiteral(leftStartExpr)
	if !ok || leftStart < 0 {
		return nil, nil, false, nil
	}
	leftEnd, ok := s.staticIntLiteral(leftEndExpr)
	if !ok || leftEnd < leftStart {
		return nil, nil, false, nil
	}
	rightStart, ok := s.staticIntLiteral(rightStartExpr)
	if !ok || rightStart < 0 {
		return nil, nil, false, nil
	}
	rightEnd, ok := s.staticIntLiteral(rightEndExpr)
	if !ok || rightEnd < rightStart {
		return nil, nil, false, nil
	}
	intType := s.g.namedType("int")
	intLLVMType, err := s.g.lowerType(intType)
	if err != nil {
		return nil, nil, true, err
	}
	leftData, leftSliceLen, err := s.emitConstantClampedStringSliceOperand(leftExpr, leftType, leftStart, leftEnd, "strsliceseq.left")
	if err != nil {
		return nil, nil, true, err
	}
	rightData, rightSliceLen, err := s.emitConstantClampedStringSliceOperand(rightExpr, rightType, rightStart, rightEnd, "strsliceseq.right")
	if err != nil {
		return nil, nil, true, err
	}
	lenEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftSliceLen, rightSliceLen, cStringFree("strsliceseq.len.eq"))
	sliceZero := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftSliceLen, llvm.ConstInt(llvm.Int64TypeInContext(s.g.context), 0, 0), cStringFree("strsliceseq.len.zero"))
	dataEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftData, rightData, cStringFree("strsliceseq.data.eq"))
	usizeType := s.g.namedType("usize")
	lenValue, err := s.coerceValue(leftSliceLen, s.g.namedType("i64"), usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	entryBlock := llvm.GetInsertBlock(s.builder)
	zeroBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceseq.zero"))
	nonZeroBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceseq.nonzero"))
	sameBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceseq.same"))
	memcmpBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceseq.memcmp"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("strsliceseq.merge"))
	llvm.BuildCondBr(s.builder, lenEqual, zeroBB, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, zeroBB)
	zeroEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildCondBr(s.builder, sliceZero, mergeBB, nonZeroBB)

	llvm.PositionBuilderAtEnd(s.builder, nonZeroBB)
	llvm.BuildCondBr(s.builder, dataEqual, sameBB, memcmpBB)

	llvm.PositionBuilderAtEnd(s.builder, sameBB)
	sameEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, memcmpBB)
	disjoint := s.g.semanticReadView().ExprsAreDisjoint(leftExpr, rightExpr)
	cmp, err := s.emitMemcmpEqualValue(leftData, rightData, lenValue, "strsliceseq.memcmp", disjoint)
	if err != nil {
		return nil, nil, true, err
	}
	memcmpEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	boolType := llvm.Int1TypeInContext(s.g.context)
	phi := llvm.BuildPhi(s.builder, boolType, cStringFree("strsliceseq.result"))
	falseValue := llvm.ConstInt(boolType, 0, 0)
	trueValue := llvm.ConstInt(boolType, 1, 0)
	values := []llvm.ValueRef{falseValue, trueValue, trueValue, cmp}
	blocks := []llvm.BlockRef{entryBlock, zeroEnd, sameEnd, memcmpEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return llvm.BuildZExt(s.builder, phi, intLLVMType, cStringFree("strsliceseq.int")), intType, true, nil
}
func (s *functionState) emitSpecializedRuntimeStringCompareCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 2 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	switch ident.Name {
	case "ctx_streq", "ctx_string_view_eq", "string_view_eq", "ctx_string_views_eq", "string_views_eq":
	default:
		return nil, nil, false, nil
	}
	if !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	leftExpr := expr.Args[0]
	rightExpr := expr.Args[1]
	leftType := s.exprType(leftExpr)
	rightType := s.exprType(rightExpr)
	if ident.Name == "ctx_streq" {
		if literalText, ok := s.staticCStringLiteral(rightExpr); ok {
			cmp, err := s.emitCStrStaticLiteralEqual(leftExpr, leftType, rightExpr, literalText)
			if err != nil {
				return nil, nil, true, err
			}
			intType := s.g.namedType("int")
			intLLVMType, err := s.g.lowerType(intType)
			if err != nil {
				return nil, nil, true, err
			}
			return llvm.BuildZExt(s.builder, cmp, intLLVMType, cStringFree("cstrlit.direct.int")), intType, true, nil
		}
		if literalText, ok := s.staticCStringLiteral(leftExpr); ok {
			cmp, err := s.emitCStrStaticLiteralEqual(rightExpr, rightType, leftExpr, literalText)
			if err != nil {
				return nil, nil, true, err
			}
			intType := s.g.namedType("int")
			intLLVMType, err := s.g.lowerType(intType)
			if err != nil {
				return nil, nil, true, err
			}
			return llvm.BuildZExt(s.builder, cmp, intLLVMType, cStringFree("cstrlit.direct.int")), intType, true, nil
		}
	}
	cmp, ok, err := s.emitSameExtentRuntimeStringCompareExpr(lexer.TOKEN_EQEQ, leftExpr, leftType, rightExpr, rightType)
	if err != nil {
		return nil, nil, true, err
	}
	if !ok {
		cmp, ok, err = s.emitDisjointRuntimeStringCompareExpr(lexer.TOKEN_EQEQ, leftExpr, leftType, rightExpr, rightType)
		if err != nil {
			return nil, nil, true, err
		}
		if !ok {
			return nil, nil, false, nil
		}
	}
	intType := s.g.namedType("int")
	intLLVMType, err := s.g.lowerType(intType)
	if err != nil {
		return nil, nil, true, err
	}
	return llvm.BuildZExt(s.builder, cmp, intLLVMType, cStringFree("streq.direct.int")), intType, true, nil
}
func isStringViewCarrierType(t semantic.Type) bool {
	return classifyRuntimeStringCompareKind(t) == runtimeStringCompareView
}
func (s *functionState) emitGlobalCStringLiteral(text string, name string) llvm.ValueRef {
	return s.emitGlobalStringBytes(text, name)
}

// emitGlobalStringBytes emits a private string constant holding EVERY byte of text plus a
// terminating NUL, and returns its address. LLVMBuildGlobalStringPtr takes a C string, so a literal
// with an embedded NUL (`"ab\0cd"`) was cut off at it: the global held `ab` while every length
// derived from the literal — an sview's len, a folded `.len` — still said 5, and reading the tail
// read past the end of the global. Otherwise the IR is exactly LLVMBuildGlobalStringPtr's: a
// private unnamed_addr constant of align 1, whose address is the global itself.
func (s *functionState) emitGlobalStringBytes(text string, name string) llvm.ValueRef {
	nameC := cString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	data := llvm.CBytes(append([]byte(text), 0))
	defer llvm.Free(data)
	initializer := llvm.ConstStringInContext(s.g.context, (*llvm.Char)(data), llvm.Unsigned(len(text)), 0)
	global := llvm.AddGlobal(s.g.module, llvm.TypeOf(initializer), nameC)
	llvm.SetLinkage(global, llvm.PrivateLinkage)
	llvm.SetGlobalConstant(global, 1)
	llvm.SetUnnamedAddress(global, llvm.GlobalUnnamedAddr)
	llvm.SetInitializer(global, initializer)
	llvm.SetAlignment(global, 1)
	return global
}
func (s *functionState) emitInternSmallStringCall(data llvm.ValueRef, lenValue llvm.ValueRef, name string) (llvm.ValueRef, error) {
	u8Type := s.g.namedType("u8")
	usizeType := s.g.namedType("usize")
	srcType := &semantic.RefType{Elem: u8Type, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	retType := &semantic.RefType{Elem: u8Type, State: semantic.RefStateNonNull, Storage: semantic.RefStorageHeap, ExplicitStorage: true}
	helperType := &semantic.FuncType{Name: "intern_small_string", Params: []semantic.Type{srcType, usizeType}, Return: retType}
	callee, err := s.g.ensureFunctionDeclared("intern_small_string", helperType)
	if err != nil {
		return nil, err
	}
	llvmFnType, err := s.g.lowerFunctionType(helperType)
	if err != nil {
		return nil, err
	}
	return s.buildCall(llvmFnType, callee, []llvm.ValueRef{data, lenValue}, name), nil
}
func (s *functionState) emitDirectStringViewCopyLarge(viewData llvm.ValueRef, viewLen llvm.ValueRef) (llvm.ValueRef, error) {
	i64Type := s.g.namedType("i64")
	usizeType := s.g.namedType("usize")
	voidType := s.g.namedType("void")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	heapVoidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageHeap, ExplicitStorage: true}
	allocType := &semantic.FuncType{Name: "alloc_perm", Params: []semantic.Type{i64Type}, Return: heapVoidRefType}
	allocCallee, err := s.g.ensureFunctionDeclared("alloc_perm", allocType)
	if err != nil {
		return nil, err
	}
	allocLLVMType, err := s.g.lowerFunctionType(allocType)
	if err != nil {
		return nil, err
	}
	oneValue := llvm.ConstInt(llvm.Int64TypeInContext(s.g.context), 1, 0)
	allocSize := llvm.BuildAdd(s.builder, viewLen, oneValue, cStringFree("svcopy.alloc.size"))
	allocPtr := s.buildCall(allocLLVMType, allocCallee, []llvm.ValueRef{allocSize}, "svcopy.alloc")

	lenUsize, err := s.coerceValue(viewLen, i64Type, usizeType)
	if err != nil {
		return nil, err
	}
	memcpyType := &semantic.FuncType{Name: "memcpy", Params: []semantic.Type{voidRefType, voidRefType, usizeType}, Return: voidRefType}
	memcpyCallee, err := s.g.ensureFunctionDeclared("memcpy", memcpyType)
	if err != nil {
		return nil, err
	}
	memcpyLLVMType, err := s.g.lowerFunctionType(memcpyType)
	if err != nil {
		return nil, err
	}
	_ = s.buildCall(memcpyLLVMType, memcpyCallee, []llvm.ValueRef{allocPtr, viewData, lenUsize}, "svcopy.memcpy")

	i8LLVMType, err := s.g.lowerBuiltin("u8")
	if err != nil {
		return nil, err
	}
	bytePtr := llvm.BuildGEP2(s.builder, i8LLVMType, allocPtr, llvmValueSlicePtr([]llvm.ValueRef{lenUsize}), 1, cStringFree("svcopy.term.ptr"))
	zeroByte := llvm.ConstInt(i8LLVMType, 0, 0)
	llvm.BuildStore(s.builder, zeroByte, bytePtr)

	return allocPtr, nil
}
func (s *functionState) emitSpecializedStringSliceCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok || ident.Name != "ctx_string_slice" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 3 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	resultType := s.exprType(expr)
	inputExpr := expr.Args[0]
	inputType := s.exprType(inputExpr)
	if _, ok := inputType.(*semantic.CStrType); !ok {
		return nil, nil, false, nil
	}
	if s.g.semanticReadView().ExprsHaveSameExtent(expr, inputExpr) {
		value, _, err := s.emitExpr(inputExpr, inputType)
		return value, resultType, true, err
	}
	sliceFacts, ok := s.g.semanticReadView().ExprOptimizationFacts(expr)
	if !ok || !sliceFacts.HasExactExtent() {
		return nil, nil, false, nil
	}
	exactLen, ok := constOptimizationExtentSize(sliceFacts.Extent)
	if !ok {
		return nil, nil, false, nil
	}
	begin, ok := parseOptimizationExtentConstInt(sliceFacts.Extent.Begin)
	if !ok || begin < 0 {
		return nil, nil, false, nil
	}
	inputValue, _, err := s.emitExpr(inputExpr, inputType)
	if err != nil {
		return nil, nil, true, err
	}
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	beginValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(begin), 0)
	sliceData := inputValue
	if begin != 0 {
		i8LLVMType, err := s.g.lowerBuiltin("u8")
		if err != nil {
			return nil, nil, true, err
		}
		indices := []llvm.ValueRef{beginValue}
		sliceData = llvm.BuildGEP2(s.builder, i8LLVMType, inputValue, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("strslice.data"))
	}
	lenValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(exactLen), 0)
	if exactLen == 0 {
		emptyPtr := s.emitGlobalCStringLiteral("", "strslice.empty")
		value, err := s.emitInternSmallStringCall(emptyPtr, lenValue, "strslice.zero.small")
		return value, resultType, true, err
	}
	if exactLen <= 8 {
		value, err := s.emitInternSmallStringCall(sliceData, lenValue, "strslice.small")
		return value, resultType, true, err
	}
	largeLen := llvm.ConstInt(llvm.Int64TypeInContext(s.g.context), llvm.UnsignedLongLong(exactLen), 0)
	value, err := s.emitDirectStringViewCopyLarge(sliceData, largeLen)
	return value, resultType, true, err
}
