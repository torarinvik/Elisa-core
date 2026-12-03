//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) boolStringViewLiteralWrapperCall(expr ast.Expr, viewParam string, literalParam string) (*ast.CallExpr, bool) {
	binary, ok := expr.(*ast.BinaryExpr)
	if !ok {
		return nil, false
	}
	if binary.Op != lexer.TOKEN_EQEQ && binary.Op != lexer.TOKEN_BANGEQ {
		return nil, false
	}
	callExpr, intLit, ok := unwrapCallComparedToZero(binary.Left, binary.Right)
	if !ok {
		callExpr, intLit, ok = unwrapCallComparedToZero(binary.Right, binary.Left)
	}
	if !ok || intLit == nil || intLit.Value != "0" {
		return nil, false
	}
	if binary.Op != lexer.TOKEN_BANGEQ {
		return nil, false
	}
	if !matchesStringViewLiteralWrapperArgs(callExpr, viewParam, literalParam) {
		return nil, false
	}
	return callExpr, true
}
func unwrapCallComparedToZero(left ast.Expr, right ast.Expr) (*ast.CallExpr, *ast.IntLit, bool) {
	callExpr, ok := left.(*ast.CallExpr)
	if !ok {
		return nil, nil, false
	}
	intLit, ok := right.(*ast.IntLit)
	if !ok {
		return nil, nil, false
	}
	return callExpr, intLit, true
}
func matchesStringViewLiteralWrapperArgs(callExpr *ast.CallExpr, viewParam string, literalParam string) bool {
	if callExpr == nil || len(callExpr.Args) != 2 {
		return false
	}
	viewIdent, ok := callExpr.Args[0].(*ast.Ident)
	if !ok || viewIdent.Name != viewParam {
		return false
	}
	return exprIsParamOrCastOfParam(callExpr.Args[1], literalParam)
}
func exprIsParamOrCastOfParam(expr ast.Expr, paramName string) bool {
	switch n := expr.(type) {
	case *ast.Ident:
		return n.Name == paramName
	case *ast.ParenExpr:
		return exprIsParamOrCastOfParam(n.Inner, paramName)
	case *ast.CastExpr:
		return exprIsParamOrCastOfParam(n.Operand, paramName)
	default:
		return false
	}
}
func stripMemcpyOperandExpr(expr ast.Expr) ast.Expr {
	for expr != nil {
		switch n := expr.(type) {
		case *ast.ParenExpr:
			expr = n.Inner
		case *ast.CastExpr:
			expr = n.Operand
		case *ast.CanExpr:
			expr = n.Expr
		default:
			return expr
		}
	}
	return nil
}
func isMemcpyViewCarrierType(t semantic.Type) bool {
	switch tt := t.(type) {
	case *semantic.ViewType, *semantic.SViewType:
		return true
	case *semantic.StructType:
		return tt != nil && (tt.Name == "DynArrayView" || tt.Name == "StringView")
	default:
		return false
	}
}
func isDynArrayViewCarrierType(t semantic.Type) bool {
	switch tt := t.(type) {
	case *semantic.ViewType:
		return true
	case *semantic.StructType:
		return tt != nil && tt.Name == "DynArrayView"
	default:
		return false
	}
}
func isDynArrayCarrierType(t semantic.Type) bool {
	switch t.(type) {
	case *semantic.DArrayType:
		return true
	default:
		return false
	}
}
func (s *functionState) memcpyDisjointCarrierExpr(expr ast.Expr) ast.Expr {
	stripped := stripMemcpyOperandExpr(expr)
	fieldExpr, ok := stripped.(*ast.FieldExpr)
	if !ok || fieldExpr.Field != "data" {
		return nil
	}
	if !isMemcpyViewCarrierType(s.exprType(fieldExpr.Object)) {
		return nil
	}
	return fieldExpr.Object
}
func (s *functionState) memcpyOperandsAreDisjoint(destExpr ast.Expr, srcExpr ast.Expr) bool {
	if s == nil || s.g == nil || s.g.result == nil {
		return false
	}
	if s.g.semanticReadView().ExprsAreDisjoint(destExpr, srcExpr) {
		return true
	}
	destCarrier := s.memcpyDisjointCarrierExpr(destExpr)
	srcCarrier := s.memcpyDisjointCarrierExpr(srcExpr)
	if destCarrier == nil || srcCarrier == nil {
		return false
	}
	return s.g.semanticReadView().ExprsAreDisjoint(destCarrier, srcCarrier)
}
func (s *functionState) emitSpecializedMemcpyCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok {
		return nil, nil, false, nil
	}
	if ident.Name != "memcpy" && ident.Name != "arena_memcpy" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 3 {
		return nil, nil, false, nil
	}
	callee, funcType, _, err := s.resolveCallTarget(expr)
	if err != nil {
		return nil, nil, true, err
	}
	if funcType == nil {
		return nil, nil, true, fmt.Errorf("copy helper target does not have a function type")
	}
	llvmFnType, err := s.g.lowerFunctionType(funcType)
	if err != nil {
		return nil, nil, true, err
	}
	args := make([]llvm.ValueRef, 0, len(expr.Args))
	for i, arg := range expr.Args {
		var expected semantic.Type
		if i < len(funcType.Params) {
			expected = funcType.Params[i]
		}
		value, _, err := s.emitExpr(arg, expected)
		if err != nil {
			return nil, nil, true, err
		}
		args = append(args, value)
	}
	callName := "calltmp"
	if isVoidType(funcType.Return) {
		callName = ""
	}
	call := s.buildCall(llvmFnType, callee, args, callName)
	if s.memcpyOperandsAreDisjoint(expr.Args[0], expr.Args[1]) {
		s.addCallSiteEnumAttribute(call, llvm.Unsigned(1), "noalias")
		s.addCallSiteEnumAttribute(call, llvm.Unsigned(2), "noalias")
	}
	return call, funcType.Return, true, nil
}
func (s *functionState) emitSpecializedArenaViewCopyCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok || ident.Name != "arena_da_copy_exact" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 2 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	dstExpr := expr.Args[0]
	srcExpr := expr.Args[1]
	dstType := s.exprType(dstExpr)
	srcType := s.exprType(srcExpr)
	if !isDynArrayViewCarrierType(dstType) || !isDynArrayViewCarrierType(srcType) {
		return nil, nil, false, nil
	}
	callee, funcType, _, err := s.resolveCallTarget(expr)
	if err != nil {
		return nil, nil, true, err
	}
	if funcType == nil {
		return nil, nil, true, fmt.Errorf("arena_da_copy_exact target does not have a function type")
	}
	exactCopyCount := uint64(0)
	hasSmallExactCopyCount := false
	if dstFacts, ok := s.g.semanticReadView().ExprOptimizationFacts(dstExpr); ok {
		if dstCount, ok := constOptimizationExtentSize(dstFacts.Extent); ok && dstCount <= smallExactArenaCopyUnrollLimit {
			if srcFacts, ok := s.g.semanticReadView().ExprOptimizationFacts(srcExpr); ok {
				if srcCount, ok := constOptimizationExtentSize(srcFacts.Extent); ok && srcCount == dstCount {
					exactCopyCount = dstCount
					hasSmallExactCopyCount = true
				}
			}
		}
	}
	disjoint := s.g.semanticReadView().ExprsAreDisjoint(dstExpr, srcExpr)
	if !hasSmallExactCopyCount && !disjoint {
		return nil, nil, false, nil
	}
	dstValue, _, err := s.emitExpr(dstExpr, dstType)
	if err != nil {
		return nil, nil, true, err
	}
	srcValue, _, err := s.emitExpr(srcExpr, srcType)
	if err != nil {
		return nil, nil, true, err
	}
	if hasSmallExactCopyCount {
		if exactCopyCount == 0 {
			return nil, funcType.Return, true, nil
		}
		var elemType semantic.Type
		switch viewType := funcType.Params[0].(type) {
		case *semantic.ViewType:
			elemType = viewType.Elem
		default:
			return nil, nil, true, fmt.Errorf("arena_da_copy_exact specialization expected view parameter, got %T", funcType.Params[0])
		}
		elemLLVMType, err := s.g.lowerType(elemType)
		if err != nil {
			return nil, nil, true, err
		}
		usizeType, err := s.g.lowerBuiltin("usize")
		if err != nil {
			return nil, nil, true, err
		}
		dstData := llvm.BuildExtractValue(s.builder, dstValue, 0, cStringFree("view.copy.dst.data"))
		srcData := llvm.BuildExtractValue(s.builder, srcValue, 0, cStringFree("view.copy.src.data"))
		domainName := ""
		dstScopeName := ""
		srcScopeName := ""
		if disjoint {
			domainName = fmt.Sprintf("elisa_core.view.copy.%p.domain", expr)
			dstScopeName = domainName + ".dst"
			srcScopeName = domainName + ".src"
		}
		for i := uint64(0); i < exactCopyCount; i++ {
			indexValue := llvm.ConstInt(usizeType, llvm.UnsignedLongLong(i), 0)
			indices := []llvm.ValueRef{indexValue}
			srcPtr := llvm.BuildGEP2(s.builder, elemLLVMType, srcData, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("view.copy.src.elem.ptr"))
			elemValue := llvm.BuildLoad2(s.builder, elemLLVMType, srcPtr, cStringFree("view.copy.elem"))
			if disjoint {
				s.attachAliasScopeMetadataWithNames(elemValue, domainName, srcScopeName, []string{dstScopeName})
			}
			dstPtr := llvm.BuildGEP2(s.builder, elemLLVMType, dstData, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("view.copy.dst.elem.ptr"))
			store := llvm.BuildStore(s.builder, elemValue, dstPtr)
			if disjoint {
				s.attachAliasScopeMetadataWithNames(store, domainName, dstScopeName, []string{srcScopeName})
			}
		}
		return nil, funcType.Return, true, nil
	}
	llvmFnType, err := s.g.lowerFunctionType(funcType)
	if err != nil {
		return nil, nil, true, err
	}
	dstData := llvm.BuildExtractValue(s.builder, dstValue, 0, cStringFree("view.copy.dst.data"))
	dstLen := llvm.BuildExtractValue(s.builder, dstValue, 1, cStringFree("view.copy.dst.len"))
	srcData := llvm.BuildExtractValue(s.builder, srcValue, 0, cStringFree("view.copy.src.data"))
	srcLen := llvm.BuildExtractValue(s.builder, srcValue, 1, cStringFree("view.copy.src.len"))
	usizeType, err := s.g.lowerBuiltin("usize")
	if err != nil {
		return nil, nil, true, err
	}
	var copyElemType semantic.Type
	if vt, ok := funcType.Params[0].(*semantic.ViewType); ok {
		copyElemType = vt.Elem
	} else {
		return nil, nil, true, fmt.Errorf("arena_da_copy_exact specialization expected view parameter, got %T", funcType.Params[0])
	}
	copyElemSize, err := s.sizeOfType(copyElemType)
	if err != nil {
		return nil, nil, true, err
	}
	copyElemSizeConst := llvm.ConstInt(usizeType, llvm.UnsignedLongLong(copyElemSize), 0)
	dstBytes := llvm.BuildMul(s.builder, dstLen, copyElemSizeConst, cStringFree("view.copy.dst.bytes"))
	srcBytes := llvm.BuildMul(s.builder, srcLen, copyElemSizeConst, cStringFree("view.copy.src.bytes"))
	zeroBytes := llvm.ConstInt(usizeType, 0, 0)
	voidType := s.g.namedType("void")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	memcpyType := s.g.cachedRuntimeHelperType("arena_memcpy", func() *semantic.FuncType {
		return &semantic.FuncType{Name: "arena_memcpy", Params: []semantic.Type{voidRefType, voidRefType, s.g.namedType("usize")}, Return: voidRefType}
	})
	memcpyCallee, err := s.g.ensureFunctionDeclared("arena_memcpy", memcpyType)
	if err != nil {
		return nil, nil, true, err
	}
	memcpyLLVMType, err := s.g.lowerFunctionType(memcpyType)
	if err != nil {
		return nil, nil, true, err
	}
	buildMemcpyNoAlias := func(byteCount llvm.ValueRef) {
		memcpyCall := s.buildCall(memcpyLLVMType, memcpyCallee, []llvm.ValueRef{dstData, srcData, byteCount}, "view.copy.memcpy")
		s.addCallSiteEnumAttribute(memcpyCall, llvm.Unsigned(1), "noalias")
		s.addCallSiteEnumAttribute(memcpyCall, llvm.Unsigned(2), "noalias")
	}

	if s.g.semanticReadView().ExprsHaveEqualExtentSize(dstExpr, srcExpr) {
		zeroCond := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), dstBytes, zeroBytes, cStringFree("view.copy.bytes.zero"))
		copyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.exact.fast"))
		mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.exact.merge"))
		llvm.BuildCondBr(s.builder, zeroCond, mergeBB, copyBB)

		llvm.PositionBuilderAtEnd(s.builder, copyBB)
		buildMemcpyNoAlias(dstBytes)
		llvm.BuildBr(s.builder, mergeBB)

		llvm.PositionBuilderAtEnd(s.builder, mergeBB)
		return nil, funcType.Return, true, nil
	}

	lenEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), dstBytes, srcBytes, cStringFree("view.copy.bytes.eq"))
	copyCheckBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.fast.check"))
	fallbackBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.fallback"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.merge"))
	llvm.BuildCondBr(s.builder, lenEqual, copyCheckBB, fallbackBB)

	llvm.PositionBuilderAtEnd(s.builder, copyCheckBB)
	zeroCond := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), dstBytes, zeroBytes, cStringFree("view.copy.bytes.zero"))
	copyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.copy.fast"))
	llvm.BuildCondBr(s.builder, zeroCond, mergeBB, copyBB)

	llvm.PositionBuilderAtEnd(s.builder, copyBB)
	buildMemcpyNoAlias(dstBytes)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, fallbackBB)
	fallbackCall := s.buildCall(llvmFnType, callee, []llvm.ValueRef{dstValue, srcValue}, "")
	_ = fallbackCall
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	return nil, funcType.Return, true, nil
}
func (s *functionState) emitSpecializedArenaViewEqCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	ident, ok := expr.Func.(*ast.Ident)
	if !ok || ident.Name != "arena_da_eq_exact" {
		return nil, nil, false, nil
	}
	if s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, ident.Name) {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 2 || s == nil || s.g == nil || s.g.result == nil {
		return nil, nil, false, nil
	}
	leftExpr := expr.Args[0]
	rightExpr := expr.Args[1]
	leftType := s.exprType(leftExpr)
	rightType := s.exprType(rightExpr)
	resultType := s.exprType(expr)
	if resultType == nil {
		resultType = s.g.namedType("bool")
	}
	if !isDynArrayViewCarrierType(leftType) || !isDynArrayViewCarrierType(rightType) {
		return nil, nil, false, nil
	}
	if !s.g.semanticReadView().ExprsHaveEqualExtentSize(leftExpr, rightExpr) {
		return nil, nil, false, nil
	}
	disjoint := s.g.semanticReadView().ExprsAreDisjoint(leftExpr, rightExpr)
	exactEqByteCount := uint64(0)
	hasSmallExactEqByteCount := false
	if elemType, ok := runtimeIndexedElemType(leftType); ok {
		if elemSize, err := s.sizeOfType(elemType); err == nil && elemSize != 0 {
			if leftFacts, ok := s.g.semanticReadView().ExprOptimizationFacts(leftExpr); ok {
				if leftCount, ok := constOptimizationExtentSize(leftFacts.Extent); ok {
					if rightFacts, ok := s.g.semanticReadView().ExprOptimizationFacts(rightExpr); ok {
						if rightCount, ok := constOptimizationExtentSize(rightFacts.Extent); ok && rightCount == leftCount {
							totalBytes := leftCount * elemSize
							if totalBytes <= smallExactArenaEqUnrollByteLimit {
								exactEqByteCount = totalBytes
								hasSmallExactEqByteCount = true
							}
						}
					}
				}
			}
		}
	}

	leftValue, _, err := s.emitExpr(leftExpr, leftType)
	if err != nil {
		return nil, nil, true, err
	}
	rightValue, _, err := s.emitExpr(rightExpr, rightType)
	if err != nil {
		return nil, nil, true, err
	}
	leftData := llvm.BuildExtractValue(s.builder, leftValue, 0, cStringFree("view.eq.left.data"))
	leftLen := llvm.BuildExtractValue(s.builder, leftValue, 1, cStringFree("view.eq.left.len"))
	rightData := llvm.BuildExtractValue(s.builder, rightValue, 0, cStringFree("view.eq.right.data"))
	if hasSmallExactEqByteCount {
		if exactEqByteCount == 0 {
			return llvm.ConstInt(llvm.Int1TypeInContext(s.g.context), 1, 0), resultType, true, nil
		}
		byteType := llvm.Int8TypeInContext(s.g.context)
		usizeType, err := s.g.lowerBuiltin("usize")
		if err != nil {
			return nil, nil, true, err
		}
		cmpResult := llvm.ConstInt(llvm.Int1TypeInContext(s.g.context), 1, 0)
		domainName := ""
		leftScopeName := ""
		rightScopeName := ""
		if disjoint {
			domainName = fmt.Sprintf("elisa_core.view.eq.%p.domain", expr)
			leftScopeName = domainName + ".left"
			rightScopeName = domainName + ".right"
		}
		for i := uint64(0); i < exactEqByteCount; i++ {
			indexValue := llvm.ConstInt(usizeType, llvm.UnsignedLongLong(i), 0)
			indices := []llvm.ValueRef{indexValue}
			leftBytePtr := llvm.BuildGEP2(s.builder, byteType, leftData, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("view.eq.left.byte.ptr"))
			leftByte := llvm.BuildLoad2(s.builder, byteType, leftBytePtr, cStringFree("view.eq.left.byte"))
			if disjoint {
				s.attachAliasScopeMetadataWithNames(leftByte, domainName, leftScopeName, []string{rightScopeName})
			}
			rightBytePtr := llvm.BuildGEP2(s.builder, byteType, rightData, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree("view.eq.right.byte.ptr"))
			rightByte := llvm.BuildLoad2(s.builder, byteType, rightBytePtr, cStringFree("view.eq.right.byte"))
			if disjoint {
				s.attachAliasScopeMetadataWithNames(rightByte, domainName, rightScopeName, []string{leftScopeName})
			}
			bytesEqual := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), leftByte, rightByte, cStringFree("view.eq.byte.eq"))
			cmpResult = llvm.BuildAnd(s.builder, cmpResult, bytesEqual, cStringFree("view.eq.byte.and"))
		}
		return cmpResult, resultType, true, nil
	}
	_ = llvm.BuildExtractValue(s.builder, rightValue, 1, cStringFree("view.eq.right.len"))
	usizeType, err := s.g.lowerBuiltin("usize")
	if err != nil {
		return nil, nil, true, err
	}
	eqElemType, ok := runtimeIndexedElemType(leftType)
	if !ok {
		return nil, nil, true, fmt.Errorf("arena_da_eq_exact specialization expected a view element type, got %s", leftType)
	}
	eqElemSize, err := s.sizeOfType(eqElemType)
	if err != nil {
		return nil, nil, true, err
	}
	byteCount := llvm.BuildMul(s.builder, leftLen, llvm.ConstInt(usizeType, llvm.UnsignedLongLong(eqElemSize), 0), cStringFree("view.eq.bytes"))
	zeroBytes := llvm.ConstInt(usizeType, 0, 0)
	zeroCond := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), byteCount, zeroBytes, cStringFree("view.eq.bytes.zero"))
	entryBlock := llvm.GetInsertBlock(s.builder)
	memcmpBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.eq.memcmp"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("view.eq.merge"))
	llvm.BuildCondBr(s.builder, zeroCond, mergeBB, memcmpBB)

	llvm.PositionBuilderAtEnd(s.builder, memcmpBB)
	cmp, err := s.emitMemcmpEqualValue(leftData, rightData, byteCount, "view.eq.memcmp", disjoint)
	if err != nil {
		return nil, nil, true, err
	}
	memcmpEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	boolType := llvm.Int1TypeInContext(s.g.context)
	phi := llvm.BuildPhi(s.builder, boolType, cStringFree("view.eq.result"))
	trueValue := llvm.ConstInt(boolType, 1, 0)
	values := []llvm.ValueRef{trueValue, cmp}
	blocks := []llvm.BlockRef{entryBlock, memcmpEnd}
	llvm.AddIncoming(phi, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), llvm.Unsigned(len(values)))
	return phi, resultType, true, nil
}
