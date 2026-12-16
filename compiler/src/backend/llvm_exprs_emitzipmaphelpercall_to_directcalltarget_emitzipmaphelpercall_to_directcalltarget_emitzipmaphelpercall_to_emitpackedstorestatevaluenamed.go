//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitZipMapHelperCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if len(expr.Args) != 4 {
		return nil, nil, true, fmt.Errorf("zip_map expects 4 arguments, got %d", len(expr.Args))
	}
	dstType, dstElemType, ok := zipMapViewInfo(s.exprType(expr.Args[0]))
	if !ok {
		return nil, nil, true, fmt.Errorf("zip_map destination expects a dense view")
	}
	src1Type, src1ElemType, ok := zipMapViewInfo(s.exprType(expr.Args[1]))
	if !ok {
		return nil, nil, true, fmt.Errorf("zip_map source 1 expects a dense view")
	}
	src2Type, src2ElemType, ok := zipMapViewInfo(s.exprType(expr.Args[2]))
	if !ok {
		return nil, nil, true, fmt.Errorf("zip_map source 2 expects a dense view")
	}
	callbackType, ok := s.exprType(expr.Args[3]).(*semantic.FuncType)
	if !ok || callbackType == nil {
		return nil, nil, true, fmt.Errorf("zip_map callback expects a function value")
	}
	dstValue, _, err := s.emitExpr(expr.Args[0], dstType)
	if err != nil {
		return nil, nil, true, err
	}
	src1Value, _, err := s.emitExpr(expr.Args[1], src1Type)
	if err != nil {
		return nil, nil, true, err
	}
	src2Value, _, err := s.emitExpr(expr.Args[2], src2Type)
	if err != nil {
		return nil, nil, true, err
	}
	callbackValue, _, err := s.emitExpr(expr.Args[3], callbackType)
	if err != nil {
		return nil, nil, true, err
	}
	dstDataPtr, err := s.emitDenseViewDataPointer(dstValue, dstElemType, "zip_map.dst")
	if err != nil {
		return nil, nil, true, err
	}
	src1DataPtr, err := s.emitDenseViewDataPointer(src1Value, src1ElemType, "zip_map.src1")
	if err != nil {
		return nil, nil, true, err
	}
	src2DataPtr, err := s.emitDenseViewDataPointer(src2Value, src2ElemType, "zip_map.src2")
	if err != nil {
		return nil, nil, true, err
	}
	dstSrc1Disjoint := s.g.semanticReadView().ExprsAreDisjoint(expr.Args[0], expr.Args[1])
	dstSrc2Disjoint := s.g.semanticReadView().ExprsAreDisjoint(expr.Args[0], expr.Args[2])
	src1Src2Disjoint := s.g.semanticReadView().ExprsAreDisjoint(expr.Args[1], expr.Args[2])
	domainName := ""
	dstScopeName := ""
	src1ScopeName := ""
	src2ScopeName := ""
	hasScopedNoAlias := dstSrc1Disjoint || dstSrc2Disjoint || src1Src2Disjoint
	if hasScopedNoAlias {
		domainName = fmt.Sprintf("elisa_core.zip_map.%p.domain", expr)
		dstScopeName = domainName + ".dst"
		src1ScopeName = domainName + ".src1"
		src2ScopeName = domainName + ".src2"
	}
	totalValue := llvm.BuildExtractValue(s.builder, dstValue, 1, cStringFree("zip_map.total"))
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	zero := llvm.ConstInt(usizeLLVMType, 0, 0)
	one := llvm.ConstInt(usizeLLVMType, 1, 0)

	entryBlock := llvm.GetInsertBlock(s.builder)
	loopCondBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("zip_map.cond"))
	loopBodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("zip_map.body"))
	loopEndBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("zip_map.end"))
	llvm.BuildBr(s.builder, loopCondBB)

	llvm.PositionBuilderAtEnd(s.builder, loopCondBB)
	indexValue := llvm.BuildPhi(s.builder, usizeLLVMType, cStringFree("zip_map.index"))
	initIndexValues := []llvm.ValueRef{zero}
	initIndexBlocks := []llvm.BlockRef{entryBlock}
	llvm.AddIncoming(indexValue, llvmValueSlicePtr(initIndexValues), llvmBlockSlicePtr(initIndexBlocks), 1)
	hasMore := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), indexValue, totalValue, cStringFree("zip_map.has_more"))
	llvm.BuildCondBr(s.builder, hasMore, loopBodyBB, loopEndBB)

	llvm.PositionBuilderAtEnd(s.builder, loopBodyBB)
	dstElemPtr, err := s.emitDenseViewIndexedAddress(dstDataPtr, dstElemType, indexValue, "zip_map.dst")
	if err != nil {
		return nil, nil, true, err
	}
	src1ElemPtr, err := s.emitDenseViewIndexedAddress(src1DataPtr, src1ElemType, indexValue, "zip_map.src1")
	if err != nil {
		return nil, nil, true, err
	}
	src2ElemPtr, err := s.emitDenseViewIndexedAddress(src2DataPtr, src2ElemType, indexValue, "zip_map.src2")
	if err != nil {
		return nil, nil, true, err
	}
	src1Elem, err := s.loadValue(src1ElemPtr, src1ElemType, "zip_map.src1.elem")
	if err != nil {
		return nil, nil, true, err
	}
	if hasScopedNoAlias {
		var noAliasScopes []string
		if dstSrc1Disjoint {
			noAliasScopes = append(noAliasScopes, dstScopeName)
		}
		if src1Src2Disjoint {
			noAliasScopes = append(noAliasScopes, src2ScopeName)
		}
		s.attachAliasScopeMetadataWithNames(src1Elem, domainName, src1ScopeName, noAliasScopes)
	}
	src2Elem, err := s.loadValue(src2ElemPtr, src2ElemType, "zip_map.src2.elem")
	if err != nil {
		return nil, nil, true, err
	}
	if hasScopedNoAlias {
		var noAliasScopes []string
		if dstSrc2Disjoint {
			noAliasScopes = append(noAliasScopes, dstScopeName)
		}
		if src1Src2Disjoint {
			noAliasScopes = append(noAliasScopes, src1ScopeName)
		}
		s.attachAliasScopeMetadataWithNames(src2Elem, domainName, src2ScopeName, noAliasScopes)
	}
	resultValue, err := s.emitFunctionValueCall(callbackValue, callbackType, []llvm.ValueRef{src1Elem, src2Elem}, "zip_map.call", nil)
	if err != nil {
		return nil, nil, true, err
	}
	coerced, err := s.coerceValue(resultValue, callbackType.Return, dstElemType)
	if err != nil {
		return nil, nil, true, err
	}
	store := llvm.BuildStore(s.builder, coerced, dstElemPtr)
	if hasScopedNoAlias {
		var noAliasScopes []string
		if dstSrc1Disjoint {
			noAliasScopes = append(noAliasScopes, src1ScopeName)
		}
		if dstSrc2Disjoint {
			noAliasScopes = append(noAliasScopes, src2ScopeName)
		}
		s.attachAliasScopeMetadataWithNames(store, domainName, dstScopeName, noAliasScopes)
	}
	nextIndex := llvm.BuildAdd(s.builder, indexValue, one, cStringFree("zip_map.index.next"))
	bodyEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, loopCondBB)
	nextIndexValues := []llvm.ValueRef{nextIndex}
	nextIndexBlocks := []llvm.BlockRef{bodyEnd}
	llvm.AddIncoming(indexValue, llvmValueSlicePtr(nextIndexValues), llvmBlockSlicePtr(nextIndexBlocks), 1)

	llvm.PositionBuilderAtEnd(s.builder, loopEndBB)
	return nil, s.g.namedType("void"), true, nil
}
func zipMapViewInfo(t semantic.Type) (semantic.Type, semantic.Type, bool) {
	switch tt := t.(type) {
	case *semantic.ViewType:
		if tt == nil || tt.SurfaceName == "packedtags" {
			return nil, nil, false
		}
		return tt, tt.Elem, true
	default:
		return nil, nil, false
	}
}
func (s *functionState) emitDenseViewDataPointer(viewValue llvm.ValueRef, elemType semantic.Type, name string) (llvm.ValueRef, error) {
	if s == nil || s.g == nil {
		return nil, fmt.Errorf("missing function state for dense view data extraction")
	}
	if elemType == nil {
		return nil, fmt.Errorf("missing dense view element type")
	}
	return llvm.BuildExtractValue(s.builder, viewValue, 0, cStringFree(name+".data")), nil
}
func (s *functionState) emitDenseViewIndexedAddress(dataPtr llvm.ValueRef, elemType semantic.Type, indexValue llvm.ValueRef, name string) (llvm.ValueRef, error) {
	if s == nil || s.g == nil {
		return nil, fmt.Errorf("missing function state for dense view indexing")
	}
	elemLLVMType, err := s.g.lowerType(elemType)
	if err != nil {
		return nil, err
	}
	indices := []llvm.ValueRef{indexValue}
	return llvm.BuildGEP2(s.builder, elemLLVMType, dataPtr, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree(name+".ptr")), nil
}
func (s *functionState) emitArenaViewSliceValue(viewValue llvm.ValueRef, viewType *semantic.ViewType, startValue llvm.ValueRef, endValue llvm.ValueRef, name string) (llvm.ValueRef, error) {
	return s.emitDenseViewSliceValue(viewValue, viewType, startValue, endValue, name)
}
func (s *functionState) emitDenseViewSliceValue(viewValue llvm.ValueRef, viewType semantic.Type, startValue llvm.ValueRef, endValue llvm.ValueRef, name string) (llvm.ValueRef, error) {
	if viewType == nil {
		return nil, fmt.Errorf("missing view type for slice helper lowering")
	}
	viewLLVMType, err := s.g.lowerType(viewType)
	if err != nil {
		return nil, err
	}
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	dataValue := llvm.BuildExtractValue(s.builder, viewValue, 0, cStringFree(name+".data"))
	lenValue := llvm.BuildExtractValue(s.builder, viewValue, 1, cStringFree(name+".len"))
	if endValue == nil {
		endValue = lenValue
	}
	var elemType semantic.Type = s.g.namedType("u8")
	if vt, ok := viewType.(*semantic.ViewType); ok {
		elemType = vt.Elem
	}
	elemSize, err := s.sizeOfType(elemType)
	if err != nil {
		return nil, err
	}
	elemSizeValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(elemSize), 0)
	lo := s.emitUnsignedMin(startValue, lenValue, usizeLLVMType, name+".lo")
	endClamped := s.emitUnsignedMin(endValue, lenValue, usizeLLVMType, name+".end.clamped")
	endAfterStart := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntUGE), endClamped, lo, cStringFree(name+".end.after.start"))
	hi := llvm.BuildSelect(s.builder, endAfterStart, endClamped, lo, cStringFree(name+".hi"))
	sliceLen := llvm.BuildSub(s.builder, hi, lo, cStringFree(name+".len.out"))
	offset := llvm.BuildMul(s.builder, lo, elemSizeValue, cStringFree(name+".offset"))
	i8Type := llvm.Int8TypeInContext(s.g.context)
	indices := []llvm.ValueRef{offset}
	sliceData := llvm.BuildGEP2(s.builder, i8Type, dataValue, llvmValueSlicePtr(indices), llvm.Unsigned(len(indices)), cStringFree(name+".data.out"))
	out := llvm.GetUndef(viewLLVMType)
	out = llvm.BuildInsertValue(s.builder, out, sliceData, 0, cStringFree(name+".view.data"))
	out = llvm.BuildInsertValue(s.builder, out, sliceLen, 1, cStringFree(name+".view.len"))
	return out, nil
}
func (s *functionState) emitChunksExactValidation(chunkSizeValue llvm.ValueRef, totalValue llvm.ValueRef, prefix string) error {
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return err
	}
	zero := llvm.ConstInt(usizeLLVMType, 0, 0)
	nonZeroBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(prefix+".nonzero"))
	okBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(prefix+".ok"))
	failBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(prefix+".fail"))
	isNonZero := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), chunkSizeValue, zero, cStringFree(prefix+".chunk.nonzero"))
	llvm.BuildCondBr(s.builder, isNonZero, nonZeroBB, failBB)

	llvm.PositionBuilderAtEnd(s.builder, failBB)
	if err := s.emitTrapUnreachable(prefix + ".fail"); err != nil {
		return err
	}

	llvm.PositionBuilderAtEnd(s.builder, nonZeroBB)
	remainder := llvm.BuildURem(s.builder, totalValue, chunkSizeValue, cStringFree(prefix+".remainder"))
	isExact := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), remainder, zero, cStringFree(prefix+".exact"))
	llvm.BuildCondBr(s.builder, isExact, okBB, failBB)

	llvm.PositionBuilderAtEnd(s.builder, okBB)
	return nil
}
func (s *functionState) emitPackedStoreConstructorValue(expr *ast.CallExpr, storeType *semantic.PackedEnumStoreType) (llvm.ValueRef, semantic.Type, error) {
	if expr == nil || len(expr.Args) != 1 {
		return nil, nil, fmt.Errorf("packed store constructor expects exactly one arena argument")
	}
	value, err := s.emitPackedStoreValue(expr.Args[0], storeType)
	if err != nil {
		return nil, nil, err
	}
	return value, storeType, nil
}

func (s *functionState) emitPackedStoreValue(arenaExpr ast.Expr, storeType *semantic.PackedEnumStoreType) (llvm.ValueRef, error) {
	if storeType == nil {
		return nil, fmt.Errorf("missing packed enum store type")
	}
	arenaPtr, _, err := s.emitAddressOrTemp(arenaExpr)
	if err != nil {
		return nil, err
	}
	return s.emitPackedStoreValueFromArenaPtr(arenaPtr, storeType)
}

// emitPackedStoreValueFromArenaPtr builds a fresh PackedStoreState backed by the given Arena pointer
// (the `{arena, row_bytes, state}` triple). Used both by an explicit `Expr.Store(arena)` and by the
// implicit region-backed store created for `new[auto] Expr.V(...)` (docs/74), which threads the
// active inferred region's arena directly as a value rather than re-emitting an arena expression.
func (s *functionState) emitPackedStoreValueFromArenaPtr(arenaPtr llvm.ValueRef, storeType *semantic.PackedEnumStoreType) (llvm.ValueRef, error) {
	if storeType == nil {
		return nil, fmt.Errorf("missing packed enum store type")
	}
	if arenaPtr == nil {
		return nil, fmt.Errorf("missing arena for region-backed packed store")
	}
	if storeType.Enum == nil {
		return nil, fmt.Errorf("packed enum store %s is missing enum metadata", storeType.Name)
	}
	rowType, err := s.g.ensurePackedEnumStorageType(storeType.Enum)
	if err != nil {
		return nil, err
	}
	rowSizeBytes, err := s.g.abiSizeOfLLVMType(rowType)
	if err != nil {
		return nil, err
	}
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	rowSizeValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(rowSizeBytes), 0)
	storeLLVMType, err := s.g.lowerPackedEnumStoreType(storeType)
	if err != nil {
		return nil, err
	}
	sideWords, err := s.g.packedEnumCommonSideTableWordCount(storeType.Enum)
	if err != nil {
		return nil, err
	}
	arenaType := s.g.namedType("Arena")
	arenaRefType := &semantic.RefType{Elem: arenaType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	voidRefType := &semantic.RefType{Elem: s.g.namedType("void"), State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	stateHelperName := "ctx_packed_store_state_new"
	stateHelperParams := []semantic.Type{arenaRefType, usizeType}
	stateArgs := []llvm.ValueRef{arenaPtr, rowSizeValue}
	if s.g.packedLoweringForStore(storeType) == packedEnumABIAoS {
		// docs/76 Slice 2: AoS store creation — same (arena, record_bytes) signature, lean record-array
		// backing instead of columns. record_bytes is the node-record (rowType) size already computed.
		if sideWords > 0 {
			// Cold commons (Stage 2): the AoS store grows a parallel dense side array — lockstep
			// chunks indexed by the same handle as the records.
			stateHelperName = "ctx_aos_store_new_with_side_words"
			stateHelperParams = []semantic.Type{arenaRefType, usizeType, usizeType}
			stateArgs = append(stateArgs, llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sideWords), 0))
		} else {
			stateHelperName = "ctx_aos_store_new"
		}
	} else if s.g.packedLoweringForStore(storeType) == packedEnumABIVariantSparse {
		if sideWords > 0 {
			stateHelperName = "ctx_packed_store_state_new_variant_sparse_with_side_words"
			stateHelperParams = []semantic.Type{arenaRefType, usizeType, usizeType}
			stateArgs = append(stateArgs, llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sideWords), 0))
		} else {
			stateHelperName = "ctx_packed_store_state_new_variant_sparse"
		}
	} else if storeType.Enum != nil && storeType.Enum.HasPackedPrefixOverride && storeType.Enum.PackedPrefixOverride == "common-only" && s.g.packedLoweringForStore(storeType) == packedEnumABIIndexSOA {
		prefixWords, err := s.g.packedEnumCommonPrefixWordCount(storeType.Enum)
		if err != nil {
			return nil, err
		}
		if sideWords > 0 {
			stateHelperName = "ctx_packed_store_state_new_with_prefix_and_side_words"
			stateHelperParams = []semantic.Type{arenaRefType, usizeType, usizeType, usizeType}
			stateArgs = append(stateArgs,
				llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(prefixWords), 0),
				llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sideWords), 0),
			)
		} else {
			stateHelperName = "ctx_packed_store_state_new_with_prefix_words"
			stateHelperParams = []semantic.Type{arenaRefType, usizeType, usizeType}
			stateArgs = append(stateArgs, llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(prefixWords), 0))
		}
	} else if sideWords > 0 {
		stateHelperName = "ctx_packed_store_state_new_with_side_words"
		stateHelperParams = []semantic.Type{arenaRefType, usizeType, usizeType}
		stateArgs = append(stateArgs, llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(sideWords), 0))
	}
	stateHelperType := &semantic.FuncType{Name: stateHelperName, Params: stateHelperParams, Return: voidRefType}
	stateCallee, err := s.g.ensureFunctionDeclared(stateHelperName, stateHelperType)
	if err != nil {
		return nil, err
	}
	stateLLVMFnType, err := s.g.lowerFunctionType(stateHelperType)
	if err != nil {
		return nil, err
	}
	stateValue := s.buildCall(stateLLVMFnType, stateCallee, stateArgs, "packed.store.state")
	storeValue := llvm.GetUndef(storeLLVMType)
	storeValue = llvm.BuildInsertValue(s.builder, storeValue, arenaPtr, 0, cStringFree("packed.store.arena"))
	storeValue = llvm.BuildInsertValue(s.builder, storeValue, rowSizeValue, 1, cStringFree("packed.store.row_bytes"))
	storeValue = llvm.BuildInsertValue(s.builder, storeValue, stateValue, 2, cStringFree("packed.store.state"))
	return storeValue, nil
}
func (s *functionState) emitPackedStoreArenaValue(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType) (llvm.ValueRef, error) {
	return s.emitPackedStoreArenaValueNamed(storeValue, storeType, "packed.store.arena.value")
}
func (s *functionState) emitPackedStoreFieldValueNamed(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType, index llvm.Unsigned, name string) (llvm.ValueRef, error) {
	if storeType == nil {
		return nil, fmt.Errorf("missing packed enum store type")
	}
	if block := llvm.GetInsertBlock(s.builder); block != nil && storeValue != nil {
		key := packedStoreExtractCacheKey{block: block, store: storeValue, index: index}
		if cached, ok := s.lookupPackedStoreFieldValue(key); ok && cached != nil {
			return cached, nil
		}
		value := llvm.BuildExtractValue(s.builder, storeValue, index, cStringFree(name))
		s.cachePackedStoreFieldValue(key, value)
		return value, nil
	}
	return llvm.BuildExtractValue(s.builder, storeValue, index, cStringFree(name)), nil
}
func (s *functionState) emitPackedStoreArenaValueNamed(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType, name string) (llvm.ValueRef, error) {
	return s.emitPackedStoreFieldValueNamed(storeValue, storeType, 0, name)
}
func (s *functionState) emitPackedStoreRowBytesValue(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType) (llvm.ValueRef, error) {
	return s.emitPackedStoreRowBytesValueNamed(storeValue, storeType, "packed.store.row_bytes.value")
}
func (s *functionState) emitPackedStoreRowBytesValueNamed(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType, name string) (llvm.ValueRef, error) {
	return s.emitPackedStoreFieldValueNamed(storeValue, storeType, 1, name)
}
func (s *functionState) emitPackedStoreStateValueNamed(storeValue llvm.ValueRef, storeType *semantic.PackedEnumStoreType, name string) (llvm.ValueRef, error) {
	return s.emitPackedStoreFieldValueNamed(storeValue, storeType, 2, name)
}
