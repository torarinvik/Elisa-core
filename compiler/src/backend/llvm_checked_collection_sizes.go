//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/lexer"
	"fmt"
)

// emitCheckedElemByteCount returns countValue * elemSize as a usize byte count,
// trapping at runtime if the multiplication would overflow usize. This closes a
// no-Unsafe-needed OOB path (deep audit #3/#4): a runtime element count times a
// fixed element size can wrap to a small byte count, causing arena_alloc to
// under-allocate while the view/darray header keeps the un-wrapped length — so
// every "in-bounds" index then reads/writes past the real allocation.
//
// elemSize is a compile-time constant, so the overflow test is a single compare
// against the constant SIZE_MAX/elemSize (no umul intrinsic needed). For
// elemSize <= 1 the product cannot exceed countValue, so the check is skipped.
func (s *functionState) emitCheckedElemByteCount(countValue llvm.ValueRef, elemSize uint64, name string) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	elemSizeValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(elemSize), 0)
	if elemSize <= 1 {
		return llvm.BuildMul(s.builder, countValue, elemSizeValue, cStringFree(name+".bytes")), nil
	}
	// maxCount = SIZE_MAX / elemSize. count > maxCount  <=>  count*elemSize overflows.
	//
	// SIZE_MAX is the TARGET's, not the host's: on a 32-bit target (wasm32) a
	// 64-bit constant silently truncates when materialised into an i32, which
	// turns the guard into a comparison against a meaningless bound.
	sizeMax := ^uint64(0)
	if bits := s.g.wordBits; bits > 0 && bits < 64 {
		sizeMax = (uint64(1) << uint(bits)) - 1
	}
	maxCount := sizeMax / elemSize
	maxCountValue := llvm.ConstInt(usizeLLVMType, llvm.UnsignedLongLong(maxCount), 0)
	overflow := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntUGT), countValue, maxCountValue, cStringFree(name+".size.overflow"))

	trapBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".size.overflow.trap"))
	contBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".size.ok"))
	llvm.BuildCondBr(s.builder, overflow, trapBB, contBB)

	llvm.PositionBuilderAtEnd(s.builder, trapBB)
	if err := s.emitTrapUnreachable(name + ".size.overflow"); err != nil {
		return nil, err
	}

	llvm.PositionBuilderAtEnd(s.builder, contBB)
	return llvm.BuildMul(s.builder, countValue, elemSizeValue, cStringFree(name+".bytes")), nil
}

func (s *functionState) emitReserveBoundExpr(expr ast.Expr, name string) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	if reserveBoundNeedsCheckedArithmetic(expr) {
		return s.emitCheckedUSizeReserveBoundExpr(expr, name)
	}
	value, _, err := s.emitExpr(expr, usizeType)
	return value, err
}

func reserveBoundNeedsCheckedArithmetic(expr ast.Expr) bool {
	if paren, ok := expr.(*ast.ParenExpr); ok && paren != nil {
		return reserveBoundNeedsCheckedArithmetic(paren.Inner)
	}
	binary, ok := expr.(*ast.BinaryExpr)
	if !ok || binary == nil {
		return false
	}
	switch binary.Op {
	case lexer.TOKEN_PLUS, lexer.TOKEN_STAR:
		return true
	}
	return false
}

func (s *functionState) emitCheckedUSizeReserveBoundExpr(expr ast.Expr, name string) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	if paren, ok := expr.(*ast.ParenExpr); ok && paren != nil {
		return s.emitCheckedUSizeReserveBoundExpr(paren.Inner, name)
	}
	binary, ok := expr.(*ast.BinaryExpr)
	if !ok || binary == nil {
		value, _, err := s.emitExpr(expr, usizeType)
		return value, err
	}
	switch binary.Op {
	case lexer.TOKEN_PLUS, lexer.TOKEN_STAR:
		left, err := s.emitCheckedUSizeReserveBoundExpr(binary.Left, name+".left")
		if err != nil {
			return nil, err
		}
		right, err := s.emitCheckedUSizeReserveBoundExpr(binary.Right, name+".right")
		if err != nil {
			return nil, err
		}
		if binary.Op == lexer.TOKEN_PLUS {
			return s.emitCheckedUSizeBinaryIntrinsic("llvm.uadd.with.overflow", left, right, name+".add")
		}
		return s.emitCheckedUSizeBinaryIntrinsic("llvm.umul.with.overflow", left, right, name+".mul")
	default:
		value, _, err := s.emitExpr(expr, usizeType)
		return value, err
	}
}

func (s *functionState) emitCheckedUSizeBinaryIntrinsic(intrinsicName string, left, right llvm.ValueRef, name string) (llvm.ValueRef, error) {
	value, overflow, err := s.emitUSizeBinaryOverflowIntrinsic(intrinsicName, left, right, name)
	if err != nil {
		return nil, err
	}
	trapBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".overflow.trap"))
	contBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".ok"))
	llvm.BuildCondBr(s.builder, overflow, trapBB, contBB)

	llvm.PositionBuilderAtEnd(s.builder, trapBB)
	if err := s.emitTrapUnreachable(name + ".overflow"); err != nil {
		return nil, err
	}

	llvm.PositionBuilderAtEnd(s.builder, contBB)
	return value, nil
}

func (s *functionState) emitUSizeBinaryOverflowIntrinsic(intrinsicName string, left, right llvm.ValueRef, name string) (llvm.ValueRef, llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	usizeLLVMType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, nil, err
	}
	fn, err := s.overflowIntrinsic(intrinsicName, usizeLLVMType)
	if err != nil {
		return nil, nil, err
	}
	call := llvm.BuildCall2(s.builder, llvm.GlobalGetValueType(fn), fn, llvmValueSlicePtr([]llvm.ValueRef{left, right}), 2, cStringFree(name+".checked"))
	value := llvm.BuildExtractValue(s.builder, call, 0, cStringFree(name+".value"))
	overflow := llvm.BuildExtractValue(s.builder, call, 1, cStringFree(name+".overflow"))
	return value, overflow, nil
}

func (s *functionState) emitCheckedUSizeAdd(left, right llvm.ValueRef, name string) (llvm.ValueRef, error) {
	return s.emitCheckedUSizeBinaryIntrinsic("llvm.uadd.with.overflow", left, right, name)
}

func (s *functionState) emitCheckedUSizeMul(left, right llvm.ValueRef, name string) (llvm.ValueRef, error) {
	return s.emitCheckedUSizeBinaryIntrinsic("llvm.umul.with.overflow", left, right, name)
}

func (s *functionState) emitSafeDoubledCapacity(currentCapacity, neededCapacity llvm.ValueRef, usizeLLVMType llvm.TypeRef, name string) (llvm.ValueRef, error) {
	doubled, overflow, err := s.emitUSizeBinaryOverflowIntrinsic("llvm.umul.with.overflow", currentCapacity, llvm.ConstInt(usizeLLVMType, 2, 0), name+".capacity.double")
	if err != nil {
		return nil, err
	}
	return llvm.BuildSelect(s.builder, overflow, neededCapacity, doubled, cStringFree(name+".capacity.double.safe")), nil
}

// signedOverflowIntrinsicName maps `+`/`-`/`*` to the LLVM signed-with-overflow intrinsic. The
// returned ok=false for any other operator (those never overflow into a wrong-sign result here).
func signedOverflowIntrinsicName(op lexer.TokenKind) (string, bool) {
	switch op {
	case lexer.TOKEN_PLUS:
		return "llvm.sadd.with.overflow", true
	case lexer.TOKEN_MINUS:
		return "llvm.ssub.with.overflow", true
	case lexer.TOKEN_STAR:
		return "llvm.smul.with.overflow", true
	default:
		return "", false
	}
}

// emitCheckedSignedBinary emits a signed `+`/`-`/`*` that TRAPS on two's-complement overflow, using
// the matching `llvm.s{add,sub,mul}.with.overflow` intrinsic on the operands' integer type. It is the
// debug/contracts-enabled lowering of signed arithmetic: trapping on overflow makes the static
// verifier's "signed arithmetic does not overflow" assumption sound in exactly the builds where
// contracts are live. Release builds keep the plain wrapping op (callers gate on the opt level).
func (s *functionState) emitCheckedSignedBinary(op lexer.TokenKind, left, right llvm.ValueRef, llvmType llvm.TypeRef, name string) (llvm.ValueRef, error) {
	intrinsicName, ok := signedOverflowIntrinsicName(op)
	if !ok {
		return nil, fmt.Errorf("no signed overflow intrinsic for operator %v", op)
	}
	fn, err := s.overflowIntrinsic(intrinsicName, llvmType)
	if err != nil {
		return nil, err
	}
	call := llvm.BuildCall2(s.builder, llvm.GlobalGetValueType(fn), fn, llvmValueSlicePtr([]llvm.ValueRef{left, right}), 2, cStringFree(name+".checked"))
	value := llvm.BuildExtractValue(s.builder, call, 0, cStringFree(name+".value"))
	overflow := llvm.BuildExtractValue(s.builder, call, 1, cStringFree(name+".overflow"))
	trapBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".overflow.trap"))
	contBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(name+".ok"))
	llvm.BuildCondBr(s.builder, overflow, trapBB, contBB)

	llvm.PositionBuilderAtEnd(s.builder, trapBB)
	if err := s.emitTrapUnreachable(name + ".overflow"); err != nil {
		return nil, err
	}

	llvm.PositionBuilderAtEnd(s.builder, contBB)
	return value, nil
}

func (s *functionState) overflowIntrinsic(name string, llvmType llvm.TypeRef) (llvm.ValueRef, error) {
	nameC := cStringFree(name)
	intrinsicID := llvm.LookupIntrinsicID(nameC, llvm.Size(len(name)))
	if intrinsicID == 0 {
		return nil, fmt.Errorf("unknown LLVM intrinsic %s", name)
	}
	return llvm.GetIntrinsicDeclaration(s.g.module, intrinsicID, llvmTypeSlicePtr([]llvm.TypeRef{llvmType}), 1), nil
}
