//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// emitBuiltinDArraySviewCall lowers `d.sview()` for `d: darray[u8] @r` to a
// bounded StringView `{data, len}` value: data = the darray's items pointer,
// len = count. Read-only; no allocation. Replaces the unsafe
// `out[0].ref[static u8&]` idiom with a length-carrying view.
func (s *functionState) emitBuiltinDArraySviewCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "as_sview" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	resultType, ok := s.exprType(expr).(*semantic.SViewType)
	if !ok || resultType == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	darrayPtr, _, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
	if err != nil {
		return nil, nil, true, err
	}
	itemsPtr, err := s.emitBuiltinDArrayItemsPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	voidPtrType := llvm.PointerTypeInContext(s.g.context, 0)
	dataValue := llvm.BuildLoad2(s.builder, voidPtrType, itemsPtr, cStringFree("darray.sview.data"))
	countPtr, usizeType, err := s.emitBuiltinDArrayCountPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, true, err
	}
	countValue := llvm.BuildLoad2(s.builder, usizeLLVMType, countPtr, cStringFree("darray.sview.count"))
	view, err := s.boundedStringView(dataValue, countValue, resultType)
	return view, resultType, true, err
}

func (s *functionState) boundedStringView(dataValue, countValue llvm.ValueRef, resultType *semantic.SViewType) (llvm.ValueRef, error) {
	usizeLLVMType := llvm.TypeOf(countValue)
	// An empty byte sequence may have a nil pointer, but StringView.data is a
	// non-null reference even when len is zero. Give empty views a process-lived
	// NUL byte rather than allowing a null pointer into the StringView carrier.
	empty := llvm.BuildICmp(
		s.builder,
		llvm.IntPredicate(llvm.IntEQ),
		countValue,
		llvm.ConstInt(usizeLLVMType, 0, 0),
		cStringFree("darray.sview.empty"),
	)
	emptyBacking := llvm.BuildGlobalStringPtr(s.builder, cStringFree(""), cStringFree("darray.sview.empty.backing"))
	dataValue = llvm.BuildSelect(s.builder, empty, emptyBacking, dataValue, cStringFree("darray.sview.data.valid"))
	sviewLLVMType, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, err
	}
	// StringView is { ptr data, i64 len }; coerce count to the len field type.
	lenFieldType := llvm.StructGetTypeAtIndex(sviewLLVMType, 1)
	lenValue := countValue
	if lenFieldType != usizeLLVMType {
		lenValue = llvm.BuildIntCast2(s.builder, countValue, lenFieldType, 0, cStringFree("darray.sview.len"))
	}
	view := llvm.GetUndef(sviewLLVMType)
	view = llvm.BuildInsertValue(s.builder, view, dataValue, 0, cStringFree("darray.sview.insert.data"))
	view = llvm.BuildInsertValue(s.builder, view, lenValue, 1, cStringFree("darray.sview.insert.len"))
	return view, nil
}

// emitBuiltinDArrayCstrCall lowers `d.cstr()` for `d: darray[u8] @r` to a
// NUL-terminated C-string pointer. A bare darray is not NUL-terminated, so this
// is NOT a reinterpret: it ensures capacity for count+1 and writes a 0 sentinel
// at items[count] WITHOUT changing count (std::string::c_str() semantics), then
// returns the items pointer. The capacity bump sources the darray's region arena
// (regionArenaOwner, ambient fallback) — exactly like a push.
func (s *functionState) emitBuiltinDArrayCstrCall(expr *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	if expr == nil {
		return nil, nil, false, nil
	}
	fieldExpr, ok := expr.Func.(*ast.FieldExpr)
	if !ok || fieldExpr == nil || fieldExpr.Field != "as_cstr" || fieldExpr.Object == nil {
		return nil, nil, false, nil
	}
	resultType, ok := s.exprType(expr).(*semantic.CStrType)
	if !ok || resultType == nil {
		return nil, nil, false, nil
	}
	receiverType := s.exprType(fieldExpr.Object)
	darrayType, receiverRefType, ok := builtinDArrayPushReceiverType(receiverType)
	if !ok || darrayType == nil {
		return nil, nil, false, nil
	}
	owner, ok := s.darrayGrowthOwner(expr, fieldExpr.Object, darrayType)
	if !ok || (owner.arenaRef == nil && owner.arenaRefPtr == nil) {
		return nil, nil, true, fmt.Errorf("%s", semantic.NoCstrCopyRegionMessage())
	}
	if owner.arenaRef == nil {
		arenaRef, err := s.treeOwnerArenaRefValue(owner, "darray.cstr.owner.arena")
		if err != nil {
			return nil, nil, true, err
		}
		owner.arenaRef = arenaRef
	}
	darrayPtr, _, err := s.emitBuiltinDArrayReceiverPtr(fieldExpr.Object, receiverRefType)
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
	currentCount := llvm.BuildLoad2(s.builder, usizeLLVMType, countPtr, cStringFree("darray.cstr.count"))
	neededValue, err := s.emitCheckedUSizeAdd(currentCount, llvm.ConstInt(usizeLLVMType, 1, 0), "darray.cstr.needed")
	if err != nil {
		return nil, nil, true, err
	}
	if err := s.emitBuiltinDArrayEnsureCapacity(darrayPtr, darrayType, owner.arenaRef, neededValue, "darray.cstr"); err != nil {
		return nil, nil, true, err
	}
	itemsPtr, err := s.emitBuiltinDArrayItemsPtr(darrayPtr, darrayType)
	if err != nil {
		return nil, nil, true, err
	}
	voidPtrType := llvm.PointerTypeInContext(s.g.context, 0)
	itemsValue := llvm.BuildLoad2(s.builder, voidPtrType, itemsPtr, cStringFree("darray.cstr.items"))
	elemLLVMType, err := s.g.lowerType(darrayType.Elem)
	if err != nil {
		return nil, nil, true, err
	}
	slotPtr := llvm.BuildGEP2(s.builder, elemLLVMType, itemsValue, llvmValueSlicePtr([]llvm.ValueRef{currentCount}), 1, cStringFree("darray.cstr.nul.slot"))
	llvm.BuildStore(s.builder, llvm.ConstInt(elemLLVMType, 0, 0), slotPtr)
	// A cstr lowers to an opaque pointer; the items pointer (start of bytes) is
	// the C-string, now NUL-terminated at [count].
	return itemsValue, resultType, true, nil
}

// emitInlineStringViewIndex matches string_view_index on 64-bit targets. Keep
// the byte load behind the bounds branch so an empty view or an index at the
// end never touches the backing pointer. LLVM can remove the check in loops
// whose index is already bounded by the view length.
func (s *functionState) emitInlineStringViewIndex(view, index llvm.ValueRef, resultType semantic.Type) (llvm.ValueRef, error) {
	resultLLVM, err := s.g.lowerType(resultType)
	if err != nil {
		return nil, err
	}
	ctx := s.g.context
	length := llvm.BuildExtractValue(s.builder, view, 1, cStringFree("sview.index.len"))
	validLength := llvm.BuildICmp(s.builder, llvm.IntSGE, length, llvm.ConstNull(llvm.TypeOf(length)), cStringFree("sview.index.valid.len"))
	// With a nonnegative length, an unsigned comparison also rejects negative indexes.
	validIndex := llvm.BuildICmp(s.builder, llvm.IntULT, index, length, cStringFree("sview.index.in.range"))
	valid := llvm.BuildAnd(s.builder, validLength, validIndex, cStringFree("sview.index.valid"))
	origin := llvm.GetInsertBlock(s.builder)
	read := llvm.AppendBasicBlockInContext(ctx, s.fnValue, cStringFree("sview.index.read"))
	join := llvm.AppendBasicBlockInContext(ctx, s.fnValue, cStringFree("sview.index.join"))
	llvm.BuildCondBr(s.builder, valid, read, join)
	llvm.PositionBuilderAtEnd(s.builder, read)
	data := llvm.BuildExtractValue(s.builder, view, 0, cStringFree("sview.index.data"))
	byteType := llvm.Int8TypeInContext(ctx)
	indices := []llvm.ValueRef{index}
	address := llvm.BuildGEP2(s.builder, byteType, data, llvmValueSlicePtr(indices), 1, cStringFree("sview.index.ptr"))
	byteValue := llvm.BuildLoad2(s.builder, byteType, address, cStringFree("sview.index.byte"))
	value := llvm.BuildZExt(s.builder, byteValue, resultLLVM, cStringFree("sview.index.wide"))
	llvm.BuildBr(s.builder, join)
	llvm.PositionBuilderAtEnd(s.builder, join)
	result := llvm.BuildPhi(s.builder, resultLLVM, cStringFree("sview.index"))
	values := []llvm.ValueRef{llvm.ConstNull(resultLLVM), value}
	blocks := []llvm.BlockRef{origin, read}
	llvm.AddIncoming(result, llvmValueSlicePtr(values), llvmBlockSlicePtr(blocks), 2)
	return result, nil
}
