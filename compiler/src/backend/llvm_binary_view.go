//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"fmt"
)

// The target data layout is authoritative even when the analyzer runs on
// a host with different alignment rules.
func (g *llvmGenerator) binaryLayout(t semantic.Type) (int, uint64, error) {
	element, err := g.lowerType(t)
	if err != nil {
		return 0, 0, err
	}
	width, safe := semantic.BinaryValueSize(t)
	if !safe || g.targetData == nil || uint64(llvm.ABISizeOfType(g.targetData, element)) != uint64(width) {
		return 0, 0, fmt.Errorf("cannot establish a padding-free binary layout for %s", t)
	}
	return width, uint64(llvm.ABIAlignmentOfType(g.targetData, element)), nil
}

// Reuse the source pointer and replace only the element count. A valid dense
// view already describes an addressable span, so the byte count fits usize.
func (s *functionState) emitBinaryBytes(call *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	source, ok := s.exprType(call.Args[0]).(*semantic.ViewType)
	if !ok {
		return nil, nil, true, fmt.Errorf("binary_bytes requires a dense view")
	}
	width, _, err := s.g.binaryLayout(source.Elem)
	if err != nil {
		return nil, nil, true, err
	}
	value, _, err := s.emitExpr(call.Args[0], source)
	if err != nil {
		return nil, nil, true, err
	}
	if width != 1 {
		count := llvm.BuildExtractValue(s.builder, value, 1, cStringFree("binary.count"))
		stride := llvm.ConstInt(llvm.TypeOf(count), llvm.UnsignedLongLong(width), 0)
		length := llvm.BuildMul(s.builder, count, stride, cStringFree("binary.length"))
		value = llvm.BuildInsertValue(s.builder, value, length, 1, cStringFree("binary.bytes"))
	}
	return value, s.exprType(call), true, nil
}

// No speculative payload load: the optional contains only a pointer and a
// count. Empty spans need no alignment and are canonicalized to a null view.
func (s *functionState) emitBinaryView(call *ast.CallExpr) (llvm.ValueRef, semantic.Type, bool, error) {
	result, ok := s.exprType(call).(*semantic.OptionalType)
	if !ok {
		return nil, nil, true, fmt.Errorf("binary_view requires an optional result")
	}
	target, ok := result.Value.(*semantic.ViewType)
	if !ok {
		return nil, nil, true, fmt.Errorf("binary_view requires a view payload")
	}
	width, alignmentBytes, err := s.g.binaryLayout(target.Elem)
	if err != nil {
		return nil, nil, true, err
	}
	value, _, err := s.emitExpr(call.Args[0], s.exprType(call.Args[0]))
	if err != nil {
		return nil, nil, true, err
	}
	data := llvm.BuildExtractValue(s.builder, value, 0, cStringFree("binary.data"))
	length := llvm.BuildExtractValue(s.builder, value, 1, cStringFree("binary.size"))
	word := llvm.TypeOf(length)
	zero := llvm.ConstInt(word, 0, 0)
	stride := llvm.ConstInt(word, llvm.UnsignedLongLong(width), 0)
	alignment := llvm.ConstInt(word, llvm.UnsignedLongLong(alignmentBytes), 0)
	address := llvm.BuildPtrToInt(s.builder, data, word, cStringFree("binary.address"))
	equalZero := func(v llvm.ValueRef) llvm.ValueRef {
		return llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntEQ), v, zero, cStringFree("binary.zero"))
	}
	aligned := equalZero(llvm.BuildURem(s.builder, address, alignment, cStringFree("binary.offset")))
	whole := equalZero(llvm.BuildURem(s.builder, length, stride, cStringFree("binary.tail")))
	empty := equalZero(length)
	complete := llvm.BuildAnd(s.builder, whole, aligned, cStringFree("binary.complete"))
	nonnull := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), address, zero, cStringFree("binary.nonnull"))
	valid := llvm.BuildAnd(s.builder, complete, nonnull, cStringFree("binary.valid"))
	present := llvm.BuildOr(s.builder, empty, valid, cStringFree("binary.present"))
	count := llvm.BuildUDiv(s.builder, length, stride, cStringFree("binary.elements"))
	payload := llvm.BuildInsertValue(s.builder, value, count, 1, cStringFree("binary.view"))
	usable := llvm.BuildAnd(s.builder, valid, llvm.BuildNot(s.builder, empty, cStringFree("binary.nonempty")), cStringFree("binary.usable"))
	payload = llvm.BuildSelect(s.builder, usable, payload, llvm.ConstNull(llvm.TypeOf(value)), cStringFree("binary.payload"))
	packed, err := s.buildOptionalValue(result, present, payload)
	return packed, result, true, err
}
