//go:build cgo

package backend

import (
	"strings"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// resolveIntrinsicOverloadTypes picks the overload type list for an overloaded LLVM
// intrinsic so that the instantiated declaration has exactly the extern's signature.
// An intrinsic is overloaded on a small number of "any" types (llvm.umax on one,
// llvm.memcpy on two, ...), not on every call argument: passing every parameter
// type mangled `llvm.umax.i64.i64` and failed verification. The candidates are the
// distinct types of the signature in order of appearance (return first), and the
// first prefix whose LLVMIntrinsicGetType equals the lowered extern type wins.
// ok=false leaves the caller's fixed per-name table in charge.
func (g *llvmGenerator) resolveIntrinsicOverloadTypes(id llvm.Unsigned, fn *semantic.FuncType) ([]llvm.TypeRef, bool, error) {
	if fn == nil {
		return nil, false, nil
	}
	want, err := g.lowerFunctionTypeForSymbol("", fn)
	if err != nil {
		return nil, false, err
	}
	signature := []semantic.Type{}
	if fn.Return != nil {
		signature = append(signature, fn.Return)
	}
	signature = append(signature, fn.Params...)
	var distinct []llvm.TypeRef
	for _, t := range signature {
		if t == nil {
			continue
		}
		lowered, err := g.lowerType(t)
		if err != nil {
			return nil, false, err
		}
		if lowered == llvm.VoidTypeInContext(g.context) {
			continue
		}
		seen := false
		for _, d := range distinct {
			if d == lowered {
				seen = true
				break
			}
		}
		if !seen {
			distinct = append(distinct, lowered)
		}
	}
	for k := 1; k <= len(distinct); k++ {
		candidate := distinct[:k]
		got := llvm.IntrinsicGetType(g.context, id, llvmTypeSlicePtr(candidate), llvm.Size(len(candidate)))
		if got == want {
			return append([]llvm.TypeRef(nil), candidate...), true, nil
		}
	}
	return nil, false, nil
}

func (g *llvmGenerator) elisaBuiltinIntrinsicFunction(name string) (llvm.ValueRef, bool) {
	name = strings.TrimSpace(name)
	if !semantic.IsElisaBuiltinIntrinsic(name) {
		return nil, false
	}
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	if existing := llvm.GetNamedFunction(g.module, nameC); existing != nil {
		return existing, true
	}
	switch name {
	case "elisa.mul_hi.u64":
		i64 := llvm.Int64TypeInContext(g.context)
		i128 := llvm.Int128TypeInContext(g.context)
		params := []llvm.TypeRef{i64, i64}
		fnType := llvm.FunctionType(i64, llvmTypeSlicePtr(params), 2, 0)
		fn := llvm.AddFunction(g.module, nameC, fnType)
		llvm.SetLinkage(fn, llvm.InternalLinkage)
		attr := "alwaysinline"
		attrC := llvm.CString(attr)
		llvm.AddAlwaysInlineAttr(g.context, fn, attrC, llvm.Size(len(attr)))
		llvm.Free(unsafe.Pointer(attrC))
		builder := llvm.CreateBuilderInContext(g.context)
		defer llvm.DisposeBuilder(builder)
		entry := llvm.AppendBasicBlockInContext(g.context, fn, cStringFree("entry"))
		llvm.PositionBuilderAtEnd(builder, entry)
		left := llvm.BuildZExt(builder, llvm.GetParam(fn, 0), i128, cStringFree("a"))
		right := llvm.BuildZExt(builder, llvm.GetParam(fn, 1), i128, cStringFree("b"))
		product := llvm.BuildNUWMul(builder, left, right, cStringFree("p"))
		high := llvm.BuildLShr(builder, product, llvm.ConstInt(i128, 64, 0), cStringFree("hi"))
		llvm.BuildRet(builder, llvm.BuildTrunc(builder, high, i64, cStringFree("r")))
		return fn, true
	case "elisa.div_wide.u64":
		i64 := llvm.Int64TypeInContext(g.context)
		i128 := llvm.Int128TypeInContext(g.context)
		params := []llvm.TypeRef{i64, i64, i64}
		fnType := llvm.FunctionType(i64, llvmTypeSlicePtr(params), 3, 0)
		fn := llvm.AddFunction(g.module, nameC, fnType)
		llvm.SetLinkage(fn, llvm.InternalLinkage)
		attr := "alwaysinline"
		attrC := llvm.CString(attr)
		llvm.AddAlwaysInlineAttr(g.context, fn, attrC, llvm.Size(len(attr)))
		llvm.Free(unsafe.Pointer(attrC))
		builder := llvm.CreateBuilderInContext(g.context)
		defer llvm.DisposeBuilder(builder)
		entry := llvm.AppendBasicBlockInContext(g.context, fn, cStringFree("entry"))
		llvm.PositionBuilderAtEnd(builder, entry)
		high := llvm.BuildZExt(builder, llvm.GetParam(fn, 0), i128, cStringFree("hi"))
		low := llvm.BuildZExt(builder, llvm.GetParam(fn, 1), i128, cStringFree("lo"))
		divisor := llvm.BuildZExt(builder, llvm.GetParam(fn, 2), i128, cStringFree("d"))
		joined := llvm.BuildOr(builder, llvm.BuildShl(builder, high, llvm.ConstInt(i128, 64, 0), cStringFree("hs")), low, cStringFree("n"))
		quotient := llvm.BuildUDiv(builder, joined, divisor, cStringFree("q"))
		llvm.BuildRet(builder, llvm.BuildTrunc(builder, quotient, i64, cStringFree("r")))
		return fn, true
	case "elisa.f64_to_bits", "elisa.f64_from_bits":
		i64 := llvm.Int64TypeInContext(g.context)
		f64 := llvm.DoubleTypeInContext(g.context)
		from, to := f64, i64
		if name == "elisa.f64_from_bits" {
			from, to = i64, f64
		}
		params := []llvm.TypeRef{from}
		fnType := llvm.FunctionType(to, llvmTypeSlicePtr(params), 1, 0)
		fn := llvm.AddFunction(g.module, nameC, fnType)
		llvm.SetLinkage(fn, llvm.InternalLinkage)
		attr := "alwaysinline"
		attrC := llvm.CString(attr)
		llvm.AddAlwaysInlineAttr(g.context, fn, attrC, llvm.Size(len(attr)))
		llvm.Free(unsafe.Pointer(attrC))
		builder := llvm.CreateBuilderInContext(g.context)
		defer llvm.DisposeBuilder(builder)
		entry := llvm.AppendBasicBlockInContext(g.context, fn, cStringFree("entry"))
		llvm.PositionBuilderAtEnd(builder, entry)
		llvm.BuildRet(builder, llvm.BuildBitCast(builder, llvm.GetParam(fn, 0), to, cStringFree("bits")))
		return fn, true
	}
	return nil, false
}
