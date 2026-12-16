//go:build cgo

package backend

import (
	"strings"

	"elisacore/src/backend/llvm"
	"elisacore/src/targetinfo"
)

// A function value is either the address of a plain function or a closure: a marked
// pointer to a {code, environment} pair. Stage1 uses the same marks (codegen_closure_mark.elisa),
// so objects of both compilers can pass each other function values.
//
// Elsewhere the mark is the lowest bit, which is clear in every function address. On
// WebAssembly a function's "address" is its index in the function table: 1, 2, 3 and so on.
// There the mark is the highest bit, which no index reaches, as engines limit a table to
// far fewer entries. The closure's address, whose lowest bit is always clear, is shifted
// right by one to make room, so a closure may live anywhere in memory.

// marksClosuresInHighBit reports whether the module is for WebAssembly.
func (g *llvmGenerator) marksClosuresInHighBit() bool {
	return strings.HasPrefix(targetinfo.ArchFromTriple(g.requestedTargetTriple), "wasm")
}

// pointerSizedInteger is the integer type that closure marks are computed in.
func (s *functionState) pointerSizedInteger() (llvm.TypeRef, error) {
	return s.g.lowerType(s.g.namedType("usize"))
}

func (s *functionState) tagLambdaClosurePointer(ptr llvm.ValueRef, name string) (llvm.ValueRef, error) {
	integer, err := s.pointerSizedInteger()
	if err != nil {
		return nil, err
	}
	address := llvm.BuildPtrToInt(s.builder, ptr, integer, cStringFree(name+".int"))
	mark := llvm.ConstInt(integer, 1, 0)
	if s.g.marksClosuresInHighBit() {
		address = llvm.BuildLShr(s.builder, address, mark, cStringFree(name+".half"))
		mark = llvm.ConstInt(integer, 1<<(llvm.GetIntTypeWidth(integer)-1), 0)
	}
	tagged := llvm.BuildOr(s.builder, address, mark, cStringFree(name+".tagged"))
	return llvm.BuildIntToPtr(s.builder, tagged, llvm.PointerTypeInContext(s.g.context, 0), cStringFree(name+".value")), nil
}

// functionValueIsClosure tests the mark of a function value, given as an integer.
func (s *functionState) functionValueIsClosure(value llvm.ValueRef, integer llvm.TypeRef, callName string) llvm.ValueRef {
	zero := llvm.ConstInt(integer, 0, 0)
	if s.g.marksClosuresInHighBit() {
		return llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntSLT), value, zero, cStringFree(callName+".callee.is_closure"))
	}
	tag := llvm.BuildAnd(s.builder, value, llvm.ConstInt(integer, 1, 0), cStringFree(callName+".callee.tag"))
	return llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), tag, zero, cStringFree(callName+".callee.is_closure"))
}

// markedClosureAddress undoes tagLambdaClosurePointer for a function value that is a closure.
func (s *functionState) markedClosureAddress(value llvm.ValueRef, integer llvm.TypeRef, callName string) llvm.ValueRef {
	mark := llvm.ConstInt(integer, 1, 0)
	name := cStringFree(callName + ".closure.int")
	var address llvm.ValueRef
	if s.g.marksClosuresInHighBit() {
		address = llvm.BuildShl(s.builder, value, mark, name)
	} else {
		address = llvm.BuildAnd(s.builder, value, llvm.ConstSub(llvm.ConstAllOnes(integer), mark), name)
	}
	return llvm.BuildIntToPtr(s.builder, address, llvm.PointerTypeInContext(s.g.context, 0), cStringFree(callName+".closure.ptr"))
}
