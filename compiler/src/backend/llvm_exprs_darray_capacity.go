//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

func (s *functionState) emitBuiltinDArrayReserveCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "reserve" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 1 {
		return nil, nil, true, fmt.Errorf("darray reserve expects 1 argument, got %d", len(expr.Args))
	}
	owner, ok := s.darrayGrowthOwner(expr, fieldExpr.Object, darrayType)
	if !ok || (owner.arenaRef == nil && owner.arenaRefPtr == nil) {
		fnName := "<unknown>"
		if s.decl != nil {
			fnName = s.decl.Name
		}
		return nil, nil, true, fmt.Errorf("%s (in function %q, expr at %v)", semantic.NoGrowthRegionMessage("darray reserve"), fnName, expr.Pos())
	}
	if owner.arenaRef == nil {
		arenaRef, err := s.treeOwnerArenaRefValue(owner, "darray.reserve.owner.arena")
		if err != nil {
			return nil, nil, true, err
		}
		owner.arenaRef = arenaRef
	}
	darrayPtr, resultType, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
	if err != nil {
		return nil, nil, true, err
	}
	neededValue, err := s.emitReserveBoundExpr(expr.Args[0], "darray.reserve.bound")
	if err != nil {
		return nil, nil, true, err
	}
	if err := s.emitBuiltinDArrayEnsureCapacity(darrayPtr, darrayType, owner.arenaRef, neededValue, "darray.reserve"); err != nil {
		return nil, nil, true, err
	}
	return darrayPtr, resultType, true, nil
}

// emitBuiltinDArrayResizeCall lowers `da.resize(n)`: ensure capacity >= n (one growth, like
// reserve) then seal count := n (like clear, but storing n instead of 0). The result is a
// fixed-length array filled by index — no per-element push.
func (s *functionState) emitBuiltinDArrayResizeCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "resize" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 1 {
		return nil, nil, true, fmt.Errorf("darray resize expects 1 argument, got %d", len(expr.Args))
	}
	owner, ok := s.darrayGrowthOwner(expr, fieldExpr.Object, darrayType)
	if !ok || (owner.arenaRef == nil && owner.arenaRefPtr == nil) {
		return nil, nil, true, fmt.Errorf("%s", semantic.NoGrowthRegionMessage("darray resize"))
	}
	if owner.arenaRef == nil {
		arenaRef, err := s.treeOwnerArenaRefValue(owner, "darray.resize.owner.arena")
		if err != nil {
			return nil, nil, true, err
		}
		owner.arenaRef = arenaRef
	}
	darrayPtr, resultType, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
	if err != nil {
		return nil, nil, true, err
	}
	neededValue, err := s.emitReserveBoundExpr(expr.Args[0], "darray.resize.bound")
	if err != nil {
		return nil, nil, true, err
	}
	if err := s.emitBuiltinDArrayEnsureCapacity(darrayPtr, darrayType, owner.arenaRef, neededValue, "darray.resize"); err != nil {
		return nil, nil, true, err
	}
	countPtr, _, err := s.emitBuiltinDArrayCountPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	// The allocator does not zero, so the elements a resize adds would otherwise
	// hold whatever the memory held before, and a shrink followed by a grow would
	// bring dropped elements back. Every added element starts as its zero value.
	// A comprehension's own resize skips the fill where each added element is
	// written before anything reads it and stale bytes could not pass for a pointer.
	if !s.filledResizeCalls[expr] || darrayElemNeedsZeroInit(darrayType.Elem, map[semantic.Type]bool{}) {
		if err := s.emitDArrayResizeZeroFillTail(darrayPtr, darrayType, countPtr, neededValue); err != nil {
			return nil, nil, true, err
		}
	}
	llvm.BuildStore(s.builder, neededValue, countPtr)
	return darrayPtr, resultType, true, nil
}

// filledResizeCall records that `call` is a resize a comprehension lowering made,
// whose loop writes every element the resize adds, and returns the call.
func (s *functionState) filledResizeCall(call *ast.CallExpr) *ast.CallExpr {
	if s.filledResizeCalls == nil {
		s.filledResizeCalls = map[*ast.CallExpr]bool{}
	}
	s.filledResizeCalls[call] = true
	return call
}

// darrayElemNeedsZeroInit reports whether an uninitialized value of t is unsafe to
// observe, because it contains a reference, handle, or dynamic-container header whose
// stale bytes would be interpreted as a valid pointer. Pure numeric and bool aggregates
// return false.
func darrayElemNeedsZeroInit(t semantic.Type, seen map[semantic.Type]bool) bool {
	if t == nil {
		return false
	}
	switch tt := t.(type) {
	case *semantic.RefType, *semantic.PackedEnumStoreType,
		*semantic.DArrayType, *semantic.DictType, *semantic.SetType,
		*semantic.ViewType, *semantic.SViewType, *semantic.CStrType,
		*semantic.PackedVariantViewType:
		return true
	case *semantic.OptionalType:
		return darrayElemNeedsZeroInit(tt.Value, seen)
	case *semantic.ArrayType:
		return darrayElemNeedsZeroInit(tt.Elem, seen)
	case *semantic.StructType:
		if seen[t] {
			return false
		}
		seen[t] = true
		for _, field := range tt.Fields {
			if darrayElemNeedsZeroInit(field.Type, seen) {
				return true
			}
		}
		return false
	case *semantic.EnumType:
		if seen[t] {
			return false
		}
		seen[t] = true
		if tt.Packed {
			return true
		}
		for _, field := range tt.Common {
			if darrayElemNeedsZeroInit(field.Type, seen) {
				return true
			}
		}
		for _, variant := range tt.Variants {
			for _, payload := range variant.Payload {
				if darrayElemNeedsZeroInit(payload, seen) {
					return true
				}
			}
		}
		return false
	case *semantic.GenericInstanceType:
		if seen[t] {
			return false
		}
		seen[t] = true
		if base, ok := tt.Base.(*semantic.StructType); ok {
			for _, field := range base.Fields {
				if darrayElemNeedsZeroInit(field.Type, seen) {
					return true
				}
			}
			return false
		}
		// Unresolved generics may hide a pointer — zero-fill conservatively.
		return true
	case *semantic.TypeParamType:
		return true
	}
	return false
}

// emitDArrayResizeZeroFillTail zeroes the byte range [oldCount, neededCount) of a
// darray's backing store. The capacity is already >= neededCount (caller ran
// emitBuiltinDArrayEnsureCapacity). A memset of a zero-length tail (shrink/no-op) is
// harmless, so the only guard needed is a saturating subtraction.
func (s *functionState) emitDArrayResizeZeroFillTail(darrayPtr llvm.ValueRef, darrayType *semantic.DArrayType, countPtr llvm.ValueRef, neededValue llvm.ValueRef) error {
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return err
	}
	oldCount := llvm.BuildLoad2(s.builder, usizeLLVMType, countPtr, cStringFree("darray.resize.oldcount"))
	grows := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntUGT), neededValue, oldCount, cStringFree("darray.resize.grows"))
	rawDelta := llvm.BuildSub(s.builder, neededValue, oldCount, cStringFree("darray.resize.rawdelta"))
	zero := llvm.ConstInt(usizeLLVMType, 0, 0)
	deltaCount := llvm.BuildSelect(s.builder, grows, rawDelta, zero, cStringFree("darray.resize.delta"))

	elemSize, err := s.sizeOfType(darrayType.Elem)
	if err != nil {
		return err
	}
	offsetBytes, err := s.emitCheckedElemByteCount(oldCount, elemSize, "darray.resize.offset")
	if err != nil {
		return err
	}
	tailBytes, err := s.emitCheckedElemByteCount(deltaCount, elemSize, "darray.resize.tail")
	if err != nil {
		return err
	}

	itemsPtr, err := s.emitBuiltinDArrayItemsPtr(darrayPtr, darrayType)
	if err != nil {
		return err
	}
	voidPtrType := llvm.PointerTypeInContext(s.g.context, 0)
	itemsValue := llvm.BuildLoad2(s.builder, voidPtrType, itemsPtr, cStringFree("darray.resize.items"))
	i8Type := llvm.Int8TypeInContext(s.g.context)
	tailPtr := llvm.BuildGEP2(s.builder, i8Type, itemsValue, llvmValueSlicePtr([]llvm.ValueRef{offsetBytes}), 1, cStringFree("darray.resize.tailptr"))

	voidType := s.g.namedType("void")
	voidRefType := &semantic.RefType{Elem: voidType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	// Match libc's `memset(void*, int, size_t)` ABI: the fill byte is i32, not
	// Elisa's 64-bit `int`.
	memsetValueType := s.g.namedType("i32")
	memsetType := &semantic.FuncType{Name: "memset", Params: []semantic.Type{voidRefType, memsetValueType, usizeType}, Return: voidRefType}
	memsetCallee, err := s.g.ensureFunctionDeclared("memset", memsetType)
	if err != nil {
		return err
	}
	memsetLLVMType, err := s.g.lowerFunctionType(memsetType)
	if err != nil {
		return err
	}
	fillZero := llvm.ConstInt(llvm.Int32TypeInContext(s.g.context), 0, 0)
	fillValue, err := s.coerceValue(fillZero, s.g.namedType("i32"), memsetValueType)
	if err != nil {
		return err
	}
	_ = s.buildCall(memsetLLVMType, memsetCallee, []llvm.ValueRef{tailPtr, fillValue, tailBytes}, "darray.resize.zerofill")
	return nil
}
func (s *functionState) emitBuiltinDArrayClearCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "clear" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 0 {
		return nil, nil, true, fmt.Errorf("darray clear expects 0 arguments, got %d", len(expr.Args))
	}
	darrayPtr, resultType, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
	if err != nil {
		return nil, nil, true, err
	}
	countPtr, usizeType, err := s.emitBuiltinDArrayCountPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	llvm.BuildStore(s.builder, llvm.ConstInt(usizeLLVMType, 0, 0), countPtr)
	return darrayPtr, resultType, true, nil
}
func (s *functionState) emitBuiltinDArrayTruncateCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "truncate" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	if len(expr.Args) != 1 {
		return nil, nil, true, fmt.Errorf("darray truncate expects 1 argument, got %d", len(expr.Args))
	}
	darrayPtr, resultType, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
	if err != nil {
		return nil, nil, true, err
	}
	countPtr, usizeType, err := s.emitBuiltinDArrayCountPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	currentCount := llvm.BuildLoad2(s.builder, usizeLLVMType, countPtr, cStringFree("darray.truncate.count"))
	limitValue, _, err := s.emitExpr(expr.Args[0], usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	shouldStore := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), limitValue, currentCount, cStringFree("darray.truncate.lt"))
	entryBlock := llvm.GetInsertBlock(s.builder)
	storeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("darray.truncate.store"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("darray.truncate.merge"))
	llvm.BuildCondBr(s.builder, shouldStore, storeBB, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, storeBB)
	llvm.BuildStore(s.builder, limitValue, countPtr)
	llvm.BuildBr(s.builder, mergeBB)

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	_ = entryBlock
	return darrayPtr, resultType, true, nil
}
func (s *functionState) emitBuiltinDArrayReceiverPtr(receiver ast.Expr, receiverRefType *semantic.RefType) (llvm.ValueRef, semantic.Type, error) {
	if receiverRefType != nil {
		ptr, _, err := s.emitExpr(receiver, receiverRefType)
		return ptr, receiverRefType, err
	}
	ptr, _, err := s.emitAddress(receiver)
	if err != nil {
		return nil, nil, err
	}
	resultType := &semantic.RefType{Elem: s.exprType(receiver), Mutable: true, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	return ptr, resultType, nil
}
func (s *functionState) emitBuiltinDArrayCountPtr(darrayPtr llvm.ValueRef, darrayType *semantic.DArrayType) (llvm.ValueRef, semantic.Type, error) {
	if darrayType == nil {
		return nil, nil, fmt.Errorf("missing darray type")
	}
	containerType, err := s.g.lowerType(darrayType)
	if err != nil {
		return nil, nil, err
	}
	countPtr := llvm.BuildStructGEP2(s.builder, containerType, darrayPtr, 1, cStringFree("darray.count.ptr"))
	return countPtr, s.g.namedType("usize"), nil
}
func (s *functionState) emitBuiltinDArrayItemsPtr(darrayPtr llvm.ValueRef, darrayType *semantic.DArrayType) (llvm.ValueRef, error) {
	if darrayType == nil {
		return nil, fmt.Errorf("missing darray type")
	}
	containerType, err := s.g.lowerType(darrayType)
	if err != nil {
		return nil, err
	}
	return llvm.BuildStructGEP2(s.builder, containerType, darrayPtr, 0, cStringFree("darray.items.ptr")), nil
}
func (s *functionState) emitBuiltinDArrayCapacityPtr(darrayPtr llvm.ValueRef, darrayType *semantic.DArrayType) (llvm.ValueRef, semantic.Type, error) {
	if darrayType == nil {
		return nil, nil, fmt.Errorf("missing darray type")
	}
	containerType, err := s.g.lowerType(darrayType)
	if err != nil {
		return nil, nil, err
	}
	capacityPtr := llvm.BuildStructGEP2(s.builder, containerType, darrayPtr, 2, cStringFree("darray.capacity.ptr"))
	return capacityPtr, s.g.namedType("usize"), nil
}
func (s *functionState) emitBuiltinStoreReceiverPtr(receiver ast.Expr, receiverRefType *semantic.RefType) (llvm.ValueRef, semantic.Type, error) {
	if receiverRefType != nil {
		ptr, _, err := s.emitExpr(receiver, receiverRefType)
		return ptr, receiverRefType.Elem, err
	}
	ptr, _, err := s.emitAddress(receiver)
	if err != nil {
		return nil, nil, err
	}
	return ptr, s.exprType(receiver), nil
}
func (s *functionState) emitBuiltinStoreFieldDArrayPtr(storePtr llvm.ValueRef, storeType semantic.Type, fieldName string) (llvm.ValueRef, *semantic.DArrayType, error) {
	fieldType, index, _, _, err := s.g.fieldInfo(storeType, fieldName)
	if err != nil {
		return nil, nil, err
	}
	darrayType, ok := fieldType.(*semantic.DArrayType)
	if !ok || darrayType == nil {
		return nil, nil, fmt.Errorf("store field %q is not a darray column", fieldName)
	}
	containerType, err := s.g.lowerType(storeType)
	if err != nil {
		return nil, nil, err
	}
	fieldPtr := llvm.BuildStructGEP2(s.builder, containerType, storePtr, llvm.Unsigned(index), cStringFree("store."+fieldName+".ptr"))
	return fieldPtr, darrayType, nil
}

// firstDArrayCapacity is the room for the first elements of an array, by the size of one: about
// one cache line, but no more than 16 and no fewer than 2 elements. Keep it in lockstep with
// `arena_first_capacity` in elisacore_std.collections.
func firstDArrayCapacity(elementBytes uint64) uint64 {
	switch {
	case elementBytes <= 4:
		return 16
	case elementBytes <= 8:
		return 8
	case elementBytes <= 16:
		return 4
	default:
		return 2
	}
}

func (s *functionState) emitBuiltinDArrayEnsureCapacity(darrayPtr llvm.ValueRef, darrayType *semantic.DArrayType, arenaRef llvm.ValueRef, neededValue llvm.ValueRef, name string) error {
	if darrayType == nil {
		return fmt.Errorf("missing darray type")
	}
	capacityPtr, usizeType, err := s.emitBuiltinDArrayCapacityPtr(darrayPtr, darrayType)
	if err != nil {
		return err
	}
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return err
	}
	currentCapacity := llvm.BuildLoad2(s.builder, usizeLLVMType, capacityPtr, cStringFree(name+".capacity"))
	hasCapacity := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntUGE), currentCapacity, neededValue, cStringFree(name+".capacity.ok"))
	growBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".grow"))
	contBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".cont"))
	llvm.BuildCondBr(s.builder, hasCapacity, contBB, growBB)

	llvm.PositionBuilderAtEnd(s.builder, growBB)
	elemSizeBytes, err := s.sizeOfType(darrayType.Elem)
	if err != nil {
		return err
	}
	firstCapacity := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(firstDArrayCapacity(elemSizeBytes)), 0)
	doubledOrNeeded, err := s.emitSafeDoubledCapacity(currentCapacity, neededValue, usizeLLVMType, name)
	if err != nil {
		return err
	}
	baseCapacity := llvm.BuildSelect(
		s.builder,
		llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), doubledOrNeeded, firstCapacity, cStringFree(name+".capacity.small")),
		firstCapacity,
		doubledOrNeeded,
		cStringFree(name+".capacity.base"),
	)
	newCapacity := llvm.BuildSelect(
		s.builder,
		llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntULT), baseCapacity, neededValue, cStringFree(name+".capacity.lt")),
		neededValue,
		baseCapacity,
		cStringFree(name+".capacity.new"),
	)
	oldSize, err := s.emitCheckedElemByteCount(currentCapacity, elemSizeBytes, name+".old")
	if err != nil {
		return err
	}
	newSize, err := s.emitCheckedElemByteCount(newCapacity, elemSizeBytes, name+".new")
	if err != nil {
		return err
	}
	itemsPtr, err := s.emitBuiltinDArrayItemsPtr(darrayPtr, darrayType)
	if err != nil {
		return err
	}
	voidPtrType := llvm.PointerTypeInContext(s.g.context, 0)
	currentItems := llvm.BuildLoad2(s.builder, voidPtrType, itemsPtr, cStringFree(name+".items"))
	isNull := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), currentItems, llvm.ConstPointerNull(voidPtrType), cStringFree(name+".items.null"))

	arenaType := s.g.namedType("Arena")
	arenaRefType := &semantic.RefType{Elem: arenaType, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	voidRefType := &semantic.RefType{Elem: s.g.namedType("void"), State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
	allocType := s.g.cachedRuntimeHelperType("arena_alloc", func() *semantic.FuncType {
		return &semantic.FuncType{Name: "arena_alloc", Params: []semantic.Type{arenaRefType, usizeType}, Return: voidRefType}
	})
	reallocType := s.g.cachedRuntimeHelperType("arena_realloc", func() *semantic.FuncType {
		return &semantic.FuncType{Name: "arena_realloc", Params: []semantic.Type{arenaRefType, voidRefType, usizeType, usizeType}, Return: voidRefType}
	})
	allocCallee, err := s.g.ensureFunctionDeclared("arena_alloc", allocType)
	if err != nil {
		return err
	}
	reallocCallee, err := s.g.ensureFunctionDeclared("arena_realloc", reallocType)
	if err != nil {
		return err
	}
	allocLLVMType, err := s.g.lowerFunctionType(allocType)
	if err != nil {
		return err
	}
	reallocLLVMType, err := s.g.lowerFunctionType(reallocType)
	if err != nil {
		return err
	}
	allocBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".alloc"))
	reallocBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".realloc"))
	storeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".store"))
	llvm.BuildCondBr(s.builder, isNull, allocBB, reallocBB)

	llvm.PositionBuilderAtEnd(s.builder, allocBB)
	allocated := s.buildCall(allocLLVMType, allocCallee, []llvm.ValueRef{arenaRef, newSize}, name+".alloc")
	allocEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, storeBB)

	llvm.PositionBuilderAtEnd(s.builder, reallocBB)
	reallocated := s.buildCall(reallocLLVMType, reallocCallee, []llvm.ValueRef{arenaRef, currentItems, oldSize, newSize}, name+".realloc")
	reallocEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, storeBB)

	llvm.PositionBuilderAtEnd(s.builder, storeBB)
	newItems := llvm.BuildPhi(s.builder, voidPtrType, cStringFree(name+".items.new"))
	llvm.AddIncoming(newItems, llvmValueSlicePtr([]llvm.ValueRef{allocated, reallocated}), llvmBlockSlicePtr([]llvm.BlockRef{allocEnd, reallocEnd}), 2)
	llvm.BuildStore(s.builder, newItems, itemsPtr)
	llvm.BuildStore(s.builder, newCapacity, capacityPtr)
	llvm.BuildBr(s.builder, contBB)

	llvm.PositionBuilderAtEnd(s.builder, contBB)
	return nil
}
func builtinStoreResultRefType(storeType *semantic.StructType) *semantic.RefType {
	return &semantic.RefType{Elem: storeType, Mutable: true, State: semantic.RefStateNonNull, Storage: semantic.RefStorageAny, ExplicitStorage: true}
}
func builtinStorePushResultType(storeType *semantic.StructType, u32Type semantic.Type) semantic.Type {
	if storeType != nil && storeType.StoreDecl != nil && storeType.StoreDecl.Soa {
		return &semantic.IDType{Tag: storeType, Storage: u32Type}
	}
	return builtinStoreResultRefType(storeType)
}
