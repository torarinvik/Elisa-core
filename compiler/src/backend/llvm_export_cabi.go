//go:build cgo

package backend

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// The C ABI at an export boundary, per target, pinned against what clang emits for
// the same struct shapes (arm64-apple-darwin, x86_64-apple-darwin,
// wasm32-unknown-unknown):
//
//	arm64  HFA (1..4 leaves of one float type): [N x float]/[N x double] in, the
//	       struct itself out. Other aggregates: <= 8 bytes i64 in / iN out at the
//	       exact width; 9..16 bytes [2 x i64]; > 16 bytes a plain pointer to a
//	       caller copy in, sret out.
//	x86-64 <= 16 bytes: each eightbyte classified INTEGER (an integer of the bytes
//	       the struct uses in it: i24, i48, i64) or SSE (float, <2 x float>,
//	       double); two eightbytes are two parameters and a {a, b} return.
//	       > 16 bytes: byval in, sret out.
//	wasm32 a single scalar leaf is that scalar; anything else byval in, sret out.
//
// Classification walks the LOWERED LLVM struct: element kinds and
// LLVMOffsetOfElement, so nested structs and arrays flatten the same way clang
// flattens them, and both compilers can run the identical algorithm.
type cAbiTarget int

const (
	cAbiArm64 cAbiTarget = iota
	cAbiX86_64
	cAbiWasm32
)

func (g *llvmGenerator) cAbiTarget() cAbiTarget {
	t := strings.ToLower(strings.TrimSpace(g.requestedTargetTriple))
	if t == "" {
		if runtime.GOARCH == "arm64" {
			return cAbiArm64
		}
		return cAbiX86_64
	}
	switch {
	case strings.HasPrefix(t, "wasm32"):
		return cAbiWasm32
	case strings.Contains(t, "arm64"), strings.Contains(t, "aarch64"):
		return cAbiArm64
	default:
		return cAbiX86_64
	}
}

const (
	cAbiLeafInt = iota
	cAbiLeafF32
	cAbiLeafF64
)

type cAbiLeaf struct {
	offset uint64
	size   uint64
	kind   int
}

func (g *llvmGenerator) cAbiFlatten(t llvm.TypeRef, base uint64, out *[]cAbiLeaf) error {
	switch llvm.GetTypeKind(t) {
	case llvm.StructTypeKind:
		n := int(llvm.CountStructElementTypes(t))
		for i := 0; i < n; i++ {
			elem := llvm.StructGetTypeAtIndex(t, llvm.Unsigned(i))
			off := uint64(llvm.OffsetOfElement(g.targetData, t, llvm.Unsigned(i)))
			if err := g.cAbiFlatten(elem, base+off, out); err != nil {
				return err
			}
		}
		return nil
	case llvm.ArrayTypeKind:
		elem := llvm.GetElementType(t)
		n := uint64(llvm.GetArrayLength2(t))
		esz := uint64(llvm.ABISizeOfType(g.targetData, elem))
		for i := uint64(0); i < n; i++ {
			if err := g.cAbiFlatten(elem, base+i*esz, out); err != nil {
				return err
			}
		}
		return nil
	case llvm.FloatTypeKind:
		*out = append(*out, cAbiLeaf{offset: base, size: 4, kind: cAbiLeafF32})
		return nil
	case llvm.DoubleTypeKind:
		*out = append(*out, cAbiLeaf{offset: base, size: 8, kind: cAbiLeafF64})
		return nil
	case llvm.IntegerTypeKind, llvm.PointerTypeKind:
		*out = append(*out, cAbiLeaf{offset: base, size: uint64(llvm.ABISizeOfType(g.targetData, t)), kind: cAbiLeafInt})
		return nil
	default:
		return fmt.Errorf("C ABI: unsupported member kind in an exported aggregate")
	}
}

// cAbiArgPlan says how one exported parameter crosses the boundary.
type cAbiArgPlan struct {
	direct      bool           // parts are the LLVM parameters; else one pointer
	parts       []llvm.TypeRef // direct: 1 or 2 parameter types
	partOffsets []uint64       // direct: byte offset of each part in the value
	byval       bool           // indirect: attach byval(T)
	aggregate   bool           // the semantic type is an aggregate at all
	llvmType    llvm.TypeRef   // the value's own lowered type
}

// cAbiRetPlan says how the exported return value crosses the boundary.
type cAbiRetPlan struct {
	direct   bool         // retType is returned; else sret
	retType  llvm.TypeRef // direct: the ABI return type
	sret     bool
	llvmType llvm.TypeRef // the value's own lowered type
}

func (g *llvmGenerator) cAbiIsAggregate(t semantic.Type) bool {
	switch t.(type) {
	case *semantic.ArrayType, *semantic.StructType, *semantic.GenericInstanceType:
		return true
	}
	return false
}

func (g *llvmGenerator) cAbiIntType(bits uint64) llvm.TypeRef {
	return llvm.IntTypeInContext(g.context, llvm.Unsigned(bits))
}

// eightbyte classification for x86-64 SysV: the ABI type of eightbyte `eb` of a
// value of `size` bytes with the given leaves, or nil when no leaf lands in it.
func (g *llvmGenerator) cAbiX86Eightbyte(leaves []cAbiLeaf, size uint64, eb uint64) llvm.TypeRef {
	lo, hi := eb*8, eb*8+8
	ints, f32s, f64s := 0, 0, 0
	for _, l := range leaves {
		if l.offset >= hi || l.offset+l.size <= lo {
			continue
		}
		switch l.kind {
		case cAbiLeafInt:
			ints++
		case cAbiLeafF32:
			f32s++
		case cAbiLeafF64:
			f64s++
		}
	}
	if ints+f32s+f64s == 0 {
		return nil
	}
	if ints > 0 {
		used := size - lo
		if used > 8 {
			used = 8
		}
		return g.cAbiIntType(used * 8)
	}
	if f64s > 0 {
		return llvm.DoubleTypeInContext(g.context)
	}
	if f32s >= 2 {
		return llvm.VectorType(llvm.FloatTypeInContext(g.context), 2)
	}
	return llvm.FloatTypeInContext(g.context)
}

func (g *llvmGenerator) cAbiClassifyArg(t semantic.Type) (cAbiArgPlan, error) {
	llvmType, err := g.lowerType(t)
	if err != nil {
		return cAbiArgPlan{}, err
	}
	if !g.cAbiIsAggregate(t) {
		return cAbiArgPlan{direct: true, parts: []llvm.TypeRef{llvmType}, partOffsets: []uint64{0}, llvmType: llvmType}, nil
	}
	if err := g.ensureTargetMachine(); err != nil {
		return cAbiArgPlan{}, err
	}
	size := uint64(llvm.ABISizeOfType(g.targetData, llvmType))
	if size == 0 {
		return cAbiArgPlan{direct: true, parts: []llvm.TypeRef{llvmType}, partOffsets: []uint64{0}, aggregate: true, llvmType: llvmType}, nil
	}
	var leaves []cAbiLeaf
	if err := g.cAbiFlatten(llvmType, 0, &leaves); err != nil {
		return cAbiArgPlan{}, err
	}
	plan := cAbiArgPlan{aggregate: true, llvmType: llvmType}
	switch g.cAbiTarget() {
	case cAbiWasm32:
		if len(leaves) == 1 {
			plan.direct = true
			plan.parts = []llvm.TypeRef{g.cAbiLeafType(leaves[0])}
			plan.partOffsets = []uint64{leaves[0].offset}
			return plan, nil
		}
		plan.byval = true
		return plan, nil
	case cAbiArm64:
		if hfaType, n, ok := g.cAbiHFA(leaves); ok {
			plan.direct = true
			plan.parts = []llvm.TypeRef{llvm.ArrayType2(hfaType, llvm.Uint64(n))}
			plan.partOffsets = []uint64{0}
			return plan, nil
		}
		if size <= 8 {
			plan.direct = true
			plan.parts = []llvm.TypeRef{g.cAbiIntType(64)}
			plan.partOffsets = []uint64{0}
			return plan, nil
		}
		if size <= 16 {
			plan.direct = true
			plan.parts = []llvm.TypeRef{llvm.ArrayType2(g.cAbiIntType(64), 2)}
			plan.partOffsets = []uint64{0}
			return plan, nil
		}
		return plan, nil // indirect, plain pointer
	default: // x86-64 SysV
		if size > 16 {
			plan.byval = true
			return plan, nil
		}
		plan.direct = true
		for eb := uint64(0); eb*8 < size; eb++ {
			if part := g.cAbiX86Eightbyte(leaves, size, eb); part != nil {
				plan.parts = append(plan.parts, part)
				plan.partOffsets = append(plan.partOffsets, eb*8)
			}
		}
		if len(plan.parts) == 0 {
			plan.parts = []llvm.TypeRef{g.cAbiIntType(size * 8)}
			plan.partOffsets = []uint64{0}
		}
		return plan, nil
	}
}

func (g *llvmGenerator) cAbiLeafType(l cAbiLeaf) llvm.TypeRef {
	switch l.kind {
	case cAbiLeafF32:
		return llvm.FloatTypeInContext(g.context)
	case cAbiLeafF64:
		return llvm.DoubleTypeInContext(g.context)
	}
	return g.cAbiIntType(l.size * 8)
}

// cAbiHFA reports a homogeneous floating-point aggregate: 1..4 leaves of one float
// kind, contiguous.
func (g *llvmGenerator) cAbiHFA(leaves []cAbiLeaf) (llvm.TypeRef, int, bool) {
	if len(leaves) == 0 || len(leaves) > 4 {
		return nil, 0, false
	}
	kind := leaves[0].kind
	if kind == cAbiLeafInt {
		return nil, 0, false
	}
	for i, l := range leaves {
		if l.kind != kind || l.offset != uint64(i)*l.size {
			return nil, 0, false
		}
	}
	return g.cAbiLeafType(leaves[0]), len(leaves), true
}

func (g *llvmGenerator) cAbiClassifyRet(t semantic.Type) (cAbiRetPlan, error) {
	llvmType, err := g.lowerType(t)
	if err != nil {
		return cAbiRetPlan{}, err
	}
	if isVoidType(t) || !g.cAbiIsAggregate(t) {
		return cAbiRetPlan{direct: true, retType: llvmType, llvmType: llvmType}, nil
	}
	return g.cAbiClassifyAggregateRet(llvmType)
}

func (g *llvmGenerator) cAbiClassifyAggregateRet(llvmType llvm.TypeRef) (cAbiRetPlan, error) {
	if err := g.ensureTargetMachine(); err != nil {
		return cAbiRetPlan{}, err
	}
	size := uint64(llvm.ABISizeOfType(g.targetData, llvmType))
	if size == 0 {
		return cAbiRetPlan{direct: true, retType: llvmType, llvmType: llvmType}, nil
	}
	var leaves []cAbiLeaf
	if err := g.cAbiFlatten(llvmType, 0, &leaves); err != nil {
		return cAbiRetPlan{}, err
	}
	plan := cAbiRetPlan{llvmType: llvmType}
	switch g.cAbiTarget() {
	case cAbiWasm32:
		if len(leaves) == 1 {
			plan.direct, plan.retType = true, g.cAbiLeafType(leaves[0])
			return plan, nil
		}
		plan.sret = true
		return plan, nil
	case cAbiArm64:
		if _, _, ok := g.cAbiHFA(leaves); ok {
			plan.direct, plan.retType = true, llvmType
			return plan, nil
		}
		if size <= 8 {
			plan.direct, plan.retType = true, g.cAbiIntType(size*8)
			return plan, nil
		}
		if size <= 16 {
			plan.direct, plan.retType = true, llvm.ArrayType2(g.cAbiIntType(64), 2)
			return plan, nil
		}
		plan.sret = true
		return plan, nil
	default:
		if size > 16 {
			plan.sret = true
			return plan, nil
		}
		var parts []llvm.TypeRef
		for eb := uint64(0); eb*8 < size; eb++ {
			if part := g.cAbiX86Eightbyte(leaves, size, eb); part != nil {
				parts = append(parts, part)
			}
		}
		plan.direct = true
		switch len(parts) {
		case 0:
			plan.retType = g.cAbiIntType(size * 8)
		case 1:
			plan.retType = parts[0]
		default:
			plan.retType = llvm.StructTypeInContext(g.context, llvmTypeSlicePtr(parts), llvm.Unsigned(len(parts)), 0)
		}
		return plan, nil
	}
}

// cAbiClassifyExportArg is cAbiClassifyArg for an export's parameter, where a view crosses
// as two C parameters, `T *data, size_t len`: each of the view's two fields is passed on its
// own, never the pair as one aggregate, so a view is placed in registers and on the stack
// exactly as C places a pointer and a size_t.
func (g *llvmGenerator) cAbiClassifyExportArg(t semantic.Type) (cAbiArgPlan, error) {
	if _, ok := t.(*semantic.ViewType); !ok {
		return g.cAbiClassifyArg(t)
	}
	llvmType, err := g.lowerType(t)
	if err != nil {
		return cAbiArgPlan{}, err
	}
	if err := g.ensureTargetMachine(); err != nil {
		return cAbiArgPlan{}, err
	}
	if llvm.GetTypeKind(llvmType) != llvm.StructTypeKind || llvm.CountStructElementTypes(llvmType) != 2 {
		return cAbiArgPlan{}, fmt.Errorf("C ABI: a view does not lower to a pointer and a length")
	}
	plan := cAbiArgPlan{direct: true, aggregate: true, llvmType: llvmType}
	for field := 0; field < 2; field++ {
		plan.parts = append(plan.parts, llvm.StructGetTypeAtIndex(llvmType, llvm.Unsigned(field)))
		plan.partOffsets = append(plan.partOffsets, uint64(llvm.OffsetOfElement(g.targetData, llvmType, llvm.Unsigned(field))))
	}
	return plan, nil
}

// exportFuncABI is the whole ABI signature of an exported function: the LLVM function
// type C sees, and the per-parameter / return plans the wrapper implements.
type exportFuncABI struct {
	fnType llvm.TypeRef
	args   []cAbiArgPlan
	ret    cAbiRetPlan
}

func (g *llvmGenerator) exportFuncABI(sig *semantic.FuncType) (exportFuncABI, error) {
	var abi exportFuncABI
	if sig == nil {
		return abi, fmt.Errorf("export without a signature")
	}
	ret, err := g.cAbiClassifyRet(sig.Return)
	if err != nil {
		return abi, err
	}
	abi.ret = ret
	var params []llvm.TypeRef
	if ret.sret {
		params = append(params, llvm.PointerTypeInContext(g.context, 0))
	}
	for _, p := range sig.Params {
		plan, err := g.cAbiClassifyExportArg(p)
		if err != nil {
			return abi, err
		}
		abi.args = append(abi.args, plan)
		if plan.direct {
			params = append(params, plan.parts...)
		} else {
			params = append(params, llvm.PointerTypeInContext(g.context, 0))
		}
	}
	retType := ret.retType
	if ret.sret {
		retType = llvm.VoidTypeInContext(g.context)
	}
	abi.fnType = llvm.FunctionType(retType, llvmTypeSlicePtr(params), llvm.Unsigned(len(params)), 0)
	return abi, nil
}

// cAbiSlot allocates a spill slot big enough for both the value and its ABI parts,
// 8-byte aligned (an i64 array), and returns it as a pointer.
func (g *llvmGenerator) cAbiSlot(builder llvm.BuilderRef, bytes uint64, name string) llvm.ValueRef {
	words := (bytes + 7) / 8
	if words == 0 {
		words = 1
	}
	arr := llvm.ArrayType2(g.cAbiIntType(64), llvm.Uint64(words))
	slot := llvm.BuildAlloca(builder, arr, cStringFree(name))
	llvm.SetAlignment(slot, 8)
	return slot
}

func (g *llvmGenerator) cAbiPtrAt(builder llvm.BuilderRef, base llvm.ValueRef, offset uint64, name string) llvm.ValueRef {
	if offset == 0 {
		return base
	}
	idx := llvm.ConstInt(g.cAbiIntType(64), llvm.UnsignedLongLong(offset), 0)
	return llvm.BuildGEP2(builder, llvm.Int8TypeInContext(g.context), base, &idx, 1, cStringFree(name))
}

// cAbiApplyAttrs attaches sret / byval to the wrapper's parameters.
func (g *llvmGenerator) cAbiApplyAttrs(fn llvm.ValueRef, abi exportFuncABI) {
	pos := 0
	if abi.ret.sret {
		g.addFuncTypeAttr(fn, llvmParamAttrIndex(0), "sret", abi.ret.llvmType)
		pos = 1
	}
	for _, a := range abi.args {
		if a.direct {
			pos += len(a.parts)
			continue
		}
		if a.byval {
			g.addFuncTypeAttr(fn, llvmParamAttrIndex(pos), "byval", a.llvmType)
		}
		pos++
	}
}

// keep unsafe referenced for the cgo build regardless of helper churn
var _ = unsafe.Pointer(nil)
