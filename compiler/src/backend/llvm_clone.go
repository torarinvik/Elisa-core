//go:build cgo

package backend

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// isCloneCallee matches both clone spellings the analyzer leaves behind: `clone[T](x)` and the
// inferred `clone(x)` (which `x.clone()` is rewritten into). IsCompilerBuiltinHelperCall then
// confirms the analyzer resolved it to the builtin rather than a user function named clone.
func isCloneCallee(expr *ast.CallExpr) bool {
	if callSpecializedIdentName(expr) == "clone" {
		return true
	}
	ident, ok := expr.Func.(*ast.Ident)
	return ok && ident != nil && ident.Name == "clone"
}

func (s *functionState) emitBuiltinCloneCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil || !isCloneCallee(expr) || s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, "clone") {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 1 {
		return nil, nil, true, fmt.Errorf("clone expects 1 argument, got %d", len(expr.Args))
	}
	targetType := s.exprType(expr)
	sourceType := s.exprType(expr.Args[0])
	if targetType == nil || sourceType == nil {
		return nil, nil, true, fmt.Errorf("clone requires resolved source and target types")
	}
	sourceValue, _, err := s.emitExpr(expr.Args[0], sourceType)
	if err != nil {
		return nil, nil, true, err
	}
	// A reference source is read through: the clone copies the referent.
	if ref, ok := semantic.StripAggregateStateType(sourceType).(*semantic.RefType); ok && ref != nil {
		if _, targetIsRef := semantic.StripAggregateStateType(targetType).(*semantic.RefType); !targetIsRef {
			sourceType = ref.Elem
			sourceValue, err = s.loadValue(sourceValue, sourceType, "clone.src")
			if err != nil {
				return nil, nil, true, err
			}
		}
	}
	value, err := s.emitCloneValue(sourceValue, sourceType, targetType, "clone")
	if err != nil {
		return nil, nil, true, err
	}
	return value, targetType, true, nil
}

// emitBuiltinCopyCall lowers copy[array[T, N]](src): a fixed-size, stack-owned
// array materialized element-for-element from a fixed-size array source. The
// semantic layer has already proven the size is a compile-time constant and the
// elements are pure value data (no region owner needed), so this is a plain
// elementwise value copy with no allocation.
func (s *functionState) emitBuiltinCopyCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil || callSpecializedIdentName(expr) != "copy" || s == nil || s.g == nil || s.g.result == nil || !s.g.result.IsCompilerBuiltinHelperCall(expr, "copy") {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 1 {
		return nil, nil, true, fmt.Errorf("copy expects 1 argument, got %d", len(expr.Args))
	}
	targetType := s.exprType(expr)
	sourceType := s.exprType(expr.Args[0])
	if targetType == nil || sourceType == nil {
		return nil, nil, true, fmt.Errorf("copy requires resolved source and target types")
	}
	sourceValue, _, err := s.emitExpr(expr.Args[0], sourceType)
	if err != nil {
		return nil, nil, true, err
	}
	arrayTarget, ok := semantic.StripAggregateStateType(targetType).(*semantic.ArrayType)
	if !ok || arrayTarget == nil {
		return nil, nil, true, fmt.Errorf("copy supports only fixed-size array targets in v1, got %s", targetType.String())
	}
	value, err := s.emitCloneArrayValue(sourceValue, semantic.StripAggregateStateType(sourceType), arrayTarget, "copy")
	if err != nil {
		return nil, nil, true, err
	}
	return value, targetType, true, nil
}

func (s *functionState) emitCloneValue(sourceValue llvm.ValueRef, sourceType semantic.Type, targetType semantic.Type, name string) (llvm.ValueRef, error) {
	targetType = semantic.StripAggregateStateType(targetType)
	sourceType = semantic.StripAggregateStateType(sourceType)
	if targetType == nil || sourceType == nil {
		return nil, fmt.Errorf("clone requires concrete source and target types")
	}
	switch tt := targetType.(type) {
	case *semantic.BuiltinType, *semantic.IDType, *semantic.AddressSpaceType, *semantic.ConstEnumType, *semantic.ErrorSetType, *semantic.NullType, *semantic.CStrType, *semantic.SViewType:
		return s.coerceValue(sourceValue, sourceType, targetType)
	case *semantic.ArrayType:
		return s.emitCloneArrayValue(sourceValue, sourceType, tt, name)
	case *semantic.DArrayType:
		return s.emitCloneDArrayValue(sourceValue, sourceType, tt, name)
	case *semantic.OptionalType:
		return s.emitCloneOptionalValue(sourceValue, sourceType, tt, name)
	case *semantic.ErrorUnionType:
		return s.emitCloneErrorUnionValue(sourceValue, sourceType, tt, name)
	case *semantic.TupleType, *semantic.StructType, *semantic.GenericInstanceType:
		return s.emitCloneStructLikeValue(sourceValue, targetType, name)
	case *semantic.EnumType:
		// Store-backed enum: the value IS the opaque handle (an integer); clone copies it.
		// The semantic layer only admits Packed enums here.
		if tt.Packed {
			return s.coerceValue(sourceValue, sourceType, targetType)
		}
		return nil, fmt.Errorf("clone does not support value enum %s in v1", targetType.String())
	default:
		return nil, fmt.Errorf("clone does not support %s in v1", targetType.String())
	}
}

func (s *functionState) emitCloneStructLikeValue(sourceValue llvm.ValueRef, targetType semantic.Type, name string) (llvm.ValueRef, error) {
	fields, err := s.g.structLiteralFields(targetType)
	if err != nil {
		return nil, err
	}
	llvmType, err := s.g.lowerType(targetType)
	if err != nil {
		return nil, err
	}
	value := llvm.GetUndef(llvmType)
	for _, field := range fields {
		sourceField := llvm.BuildExtractValue(s.builder, sourceValue, llvm.Unsigned(field.Index), cStringFree(name+"."+field.Decl.Name+".src"))
		clonedField, err := s.emitCloneValue(sourceField, field.Type, field.Type, name+"."+field.Decl.Name)
		if err != nil {
			return nil, err
		}
		value = llvm.BuildInsertValue(s.builder, value, clonedField, llvm.Unsigned(field.Index), cStringFree(name+"."+field.Decl.Name+".dst"))
	}
	return value, nil
}

func (s *functionState) emitCloneArrayValue(sourceValue llvm.ValueRef, sourceType semantic.Type, targetType *semantic.ArrayType, name string) (llvm.ValueRef, error) {
	sourceArray, ok := sourceType.(*semantic.ArrayType)
	if !ok || sourceArray == nil || !targetType.HasConstSize {
		return nil, fmt.Errorf("clone array expects a fixed array source")
	}
	llvmType, err := s.g.lowerType(targetType)
	if err != nil {
		return nil, err
	}
	value := llvm.GetUndef(llvmType)
	for i := int64(0); i < targetType.ConstSize; i++ {
		sourceElem := llvm.BuildExtractValue(s.builder, sourceValue, llvm.Unsigned(i), cStringFree(name+".src.elem"))
		clonedElem, err := s.emitCloneValue(sourceElem, sourceArray.Elem, targetType.Elem, name+".elem")
		if err != nil {
			return nil, err
		}
		value = llvm.BuildInsertValue(s.builder, value, clonedElem, llvm.Unsigned(i), cStringFree(name+".dst.elem"))
	}
	return value, nil
}

func (s *functionState) emitCloneDArrayValue(sourceValue llvm.ValueRef, sourceType semantic.Type, targetType *semantic.DArrayType, name string) (llvm.ValueRef, error) {
	owner, ok := s.regionArenaOwner(targetType.Region)
	if !ok {
		owner, ok = s.lookupTreeAllocOwner()
	}
	if !ok {
		return nil, fmt.Errorf("clone of %s requires an active in <owner>: scope", targetType.String())
	}
	llvmResultType, err := s.g.lowerType(targetType)
	if err != nil {
		return nil, err
	}
	zeroResult, err := s.zeroValue(targetType)
	if err != nil {
		return nil, err
	}
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	zeroCount := llvm.ConstInt(usizeLLVMType, 0, 0)

	materialize := func(allocPtr, countValue llvm.ValueRef) llvm.ValueRef {
		materialized := llvm.GetUndef(llvmResultType)
		materialized = llvm.BuildInsertValue(s.builder, materialized, allocPtr, 0, cStringFree(name+".items"))
		materialized = llvm.BuildInsertValue(s.builder, materialized, countValue, 1, cStringFree(name+".count"))
		materialized = llvm.BuildInsertValue(s.builder, materialized, countValue, 2, cStringFree(name+".capacity"))
		return materialized
	}

	cloneDynamicElems := func(sourceData llvm.ValueRef, sourceElemType semantic.Type, countValue llvm.ValueRef) (llvm.ValueRef, error) {
		elemSizeBytes, err := s.sizeOfType(targetType.Elem)
		if err != nil {
			return nil, err
		}
		byteCount, err := s.emitCheckedElemByteCount(countValue, elemSizeBytes, name)
		if err != nil {
			return nil, err
		}
		allocPtr, err := s.emitTreeOwnerAllocBytes(owner, byteCount, name)
		if err != nil {
			return nil, err
		}
		if _, plain := targetType.Elem.(*semantic.BuiltinType); plain && semantic.SameType(sourceElemType, targetType.Elem) {
			if err := s.emitArenaMemcpy(allocPtr, sourceData, byteCount, name+".memcpy"); err != nil {
				return nil, err
			}
			return materialize(allocPtr, countValue), nil
		}
		elemLLVMType, err := s.g.lowerType(targetType.Elem)
		if err != nil {
			return nil, err
		}
		loopEntry := llvm.GetInsertBlock(s.builder)
		one := llvm.ConstInt(usizeLLVMType, 1, 0)
		loopBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".loop"))
		bodyBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".body"))
		endBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".end"))
		llvm.BuildBr(s.builder, loopBB)
		llvm.PositionBuilderAtEnd(s.builder, loopBB)
		indexValue := llvm.BuildPhi(s.builder, usizeLLVMType, cStringFree(name+".index"))
		more := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), indexValue, countValue, cStringFree(name+".cond"))
		llvm.BuildCondBr(s.builder, more, bodyBB, endBB)

		llvm.PositionBuilderAtEnd(s.builder, bodyBB)
		sourcePtr := llvm.BuildGEP2(s.builder, elemLLVMType, sourceData, llvmValueSlicePtr([]llvm.ValueRef{indexValue}), 1, cStringFree(name+".src.ptr"))
		sourceElem := llvm.BuildLoad2(s.builder, elemLLVMType, sourcePtr, cStringFree(name+".src.elem"))
		clonedElem, err := s.emitCloneValue(sourceElem, sourceElemType, targetType.Elem, name+".elem")
		if err != nil {
			return nil, err
		}
		destPtr := llvm.BuildGEP2(s.builder, elemLLVMType, allocPtr, llvmValueSlicePtr([]llvm.ValueRef{indexValue}), 1, cStringFree(name+".dst.ptr"))
		llvm.BuildStore(s.builder, clonedElem, destPtr)
		next := llvm.BuildAdd(s.builder, indexValue, one, cStringFree(name+".next"))
		// A nested element clone may append blocks. The back edge comes
		// from the block where that clone leaves the builder.
		backEdge := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, loopBB)
		llvm.AddIncoming(indexValue, llvmValueSlicePtr([]llvm.ValueRef{zeroCount, next}), llvmBlockSlicePtr([]llvm.BlockRef{loopEntry, backEdge}), 2)

		llvm.PositionBuilderAtEnd(s.builder, endBB)
		return materialize(allocPtr, countValue), nil
	}

	buildMaterializedFromDynamicSource := func(sourceData llvm.ValueRef, sourceElemType semantic.Type, countValue llvm.ValueRef) (llvm.ValueRef, error) {
		zeroCond := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), countValue, zeroCount, cStringFree(name+".count.zero"))
		allocBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".alloc"))
		mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".merge"))
		entryBlock := llvm.GetInsertBlock(s.builder)
		llvm.BuildCondBr(s.builder, zeroCond, mergeBB, allocBB)

		llvm.PositionBuilderAtEnd(s.builder, allocBB)
		materialized, err := cloneDynamicElems(sourceData, sourceElemType, countValue)
		if err != nil {
			return nil, err
		}
		allocEnd := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, mergeBB)

		llvm.PositionBuilderAtEnd(s.builder, mergeBB)
		phi := llvm.BuildPhi(s.builder, llvmResultType, cStringFree(name+".result"))
		llvm.AddIncoming(phi, llvmValueSlicePtr([]llvm.ValueRef{zeroResult, materialized}), llvmBlockSlicePtr([]llvm.BlockRef{entryBlock, allocEnd}), 2)
		return phi, nil
	}

	switch st := sourceType.(type) {
	case *semantic.DArrayType:
		sourceData := llvm.BuildExtractValue(s.builder, sourceValue, 0, cStringFree(name+".src.data"))
		countValue := llvm.BuildExtractValue(s.builder, sourceValue, 1, cStringFree(name+".src.count"))
		return buildMaterializedFromDynamicSource(sourceData, st.Elem, countValue)
	case *semantic.ViewType:
		sourceData := llvm.BuildExtractValue(s.builder, sourceValue, 0, cStringFree(name+".src.data"))
		countValue := llvm.BuildExtractValue(s.builder, sourceValue, 1, cStringFree(name+".src.len"))
		return buildMaterializedFromDynamicSource(sourceData, st.Elem, countValue)
	case *semantic.SViewType:
		// sview = { data ptr (field 0), len i64 (field 1) }. Deep-copy the viewed
		// u8 bytes into the region, producing an owned darray[u8] / dstr.
		sourceData := llvm.BuildExtractValue(s.builder, sourceValue, 0, cStringFree(name+".src.data"))
		lenValue := llvm.BuildExtractValue(s.builder, sourceValue, 1, cStringFree(name+".src.len"))
		countValue, err := s.coerceValue(lenValue, s.g.namedType("i64"), usizeType)
		if err != nil {
			return nil, err
		}
		return buildMaterializedFromDynamicSource(sourceData, s.g.namedType("u8"), countValue)
	case *semantic.ArrayType:
		if !st.HasConstSize {
			return nil, fmt.Errorf("clone does not support non-constant array sources")
		}
		if st.ConstSize == 0 {
			return zeroResult, nil
		}
		elemSizeBytes, err := s.sizeOfType(targetType.Elem)
		if err != nil {
			return nil, err
		}
		countConst := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(st.ConstSize), 0)
		byteCount := llvm.BuildMul(s.builder, countConst, llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(elemSizeBytes), 0), cStringFree(name+".bytes"))
		allocPtr, err := s.emitTreeOwnerAllocBytes(owner, byteCount, name)
		if err != nil {
			return nil, err
		}
		if _, plain := targetType.Elem.(*semantic.BuiltinType); plain && semantic.SameType(st.Elem, targetType.Elem) {
			llvm.BuildStore(s.builder, sourceValue, allocPtr)
			return materialize(allocPtr, countConst), nil
		}
		elemLLVMType, err := s.g.lowerType(targetType.Elem)
		if err != nil {
			return nil, err
		}
		for i := int64(0); i < st.ConstSize; i++ {
			sourceElem := llvm.BuildExtractValue(s.builder, sourceValue, llvm.Unsigned(i), cStringFree(name+".src.elem"))
			clonedElem, err := s.emitCloneValue(sourceElem, st.Elem, targetType.Elem, name+".elem")
			if err != nil {
				return nil, err
			}
			indexValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(i), 0)
			destPtr := llvm.BuildGEP2(s.builder, elemLLVMType, allocPtr, llvmValueSlicePtr([]llvm.ValueRef{indexValue}), 1, cStringFree(name+".dst.ptr"))
			llvm.BuildStore(s.builder, clonedElem, destPtr)
		}
		return materialize(allocPtr, countConst), nil
	default:
		return nil, fmt.Errorf("clone cannot materialize %s into %s", sourceType.String(), targetType.String())
	}
}

func (s *functionState) emitCloneOptionalValue(sourceValue llvm.ValueRef, sourceType semantic.Type, targetType *semantic.OptionalType, name string) (llvm.ValueRef, error) {
	sourceOptional, ok := sourceType.(*semantic.OptionalType)
	if !ok || sourceOptional == nil {
		return nil, fmt.Errorf("clone optional expects optional source")
	}
	presentValue, err := s.extractOptionalPresent(sourceValue, sourceOptional)
	if err != nil {
		return nil, err
	}
	presentBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".present"))
	absentBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".absent"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".merge"))
	llvm.BuildCondBr(s.builder, presentValue, presentBB, absentBB)

	llvm.PositionBuilderAtEnd(s.builder, presentBB)
	payloadValue, err := s.extractOptionalPayload(sourceValue, sourceOptional)
	if err != nil {
		return nil, err
	}
	clonedPayload, err := s.emitCloneValue(payloadValue, sourceOptional.Value, targetType.Value, name+".payload")
	if err != nil {
		return nil, err
	}
	someValue, err := s.buildOptionalSome(targetType, clonedPayload)
	if err != nil {
		return nil, err
	}
	presentEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, absentBB)
	noneValue, err := s.buildOptionalNone(targetType)
	if err != nil {
		return nil, err
	}
	absentEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	optionalLLVMType, err := s.g.lowerType(targetType)
	if err != nil {
		return nil, err
	}
	phi := llvm.BuildPhi(s.builder, optionalLLVMType, cStringFree(name+".result"))
	llvm.AddIncoming(phi, llvmValueSlicePtr([]llvm.ValueRef{someValue, noneValue}), llvmBlockSlicePtr([]llvm.BlockRef{presentEnd, absentEnd}), 2)
	return phi, nil
}

func (s *functionState) emitCloneErrorUnionValue(sourceValue llvm.ValueRef, sourceType semantic.Type, targetType *semantic.ErrorUnionType, name string) (llvm.ValueRef, error) {
	sourceUnion, ok := sourceType.(*semantic.ErrorUnionType)
	if !ok || sourceUnion == nil {
		return nil, fmt.Errorf("clone error union expects error-union source")
	}
	errorCode, err := s.extractErrorUnionCode(sourceValue, sourceUnion)
	if err != nil {
		return nil, err
	}
	codeLLVMType, err := s.g.lowerType(sourceUnion.Errors)
	if err != nil {
		return nil, err
	}
	zeroCode := llvm.ConstInt(codeLLVMType, 0, 0)
	success := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), errorCode, zeroCode, cStringFree(name+".ok"))
	successBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".success"))
	failureBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".failure"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".merge"))
	llvm.BuildCondBr(s.builder, success, successBB, failureBB)

	llvm.PositionBuilderAtEnd(s.builder, successBB)
	payloadValue, err := s.extractErrorUnionPayload(sourceValue, sourceUnion)
	if err != nil {
		return nil, err
	}
	clonedPayload, err := s.emitCloneValue(payloadValue, sourceUnion.Value, targetType.Value, name+".payload")
	if err != nil {
		return nil, err
	}
	successValue, err := s.buildErrorUnionSuccess(targetType, clonedPayload)
	if err != nil {
		return nil, err
	}
	successEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, failureBB)
	failureValue, err := s.buildErrorUnionFailure(targetType, errorCode)
	if err != nil {
		return nil, err
	}
	failureEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	unionLLVMType, err := s.g.lowerType(targetType)
	if err != nil {
		return nil, err
	}
	phi := llvm.BuildPhi(s.builder, unionLLVMType, cStringFree(name+".result"))
	llvm.AddIncoming(phi, llvmValueSlicePtr([]llvm.ValueRef{successValue, failureValue}), llvmBlockSlicePtr([]llvm.BlockRef{successEnd, failureEnd}), 2)
	return phi, nil
}
