//go:build cgo

package backend

import (
	"runtime"
	"strings"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// targetUsesByvalAggregateArgs reports whether memory-class aggregate arguments
// should carry the LLVM "byval" attribute under the active target's C ABI.
//
// On x86-64 SysV, a memory-class argument is passed on the stack and "byval" is
// the correct lowering. On arm64 (AAPCS / Apple), a composite larger than 16
// bytes is instead passed *indirectly* — the caller copies it and passes a plain
// pointer (in a GP register), with no "byval" attribute (this is what clang
// emits). Since convertByvalArgs already materializes the caller-side copy and
// the parameter's LLVM type is a plain pointer either way, the only difference
// is whether the attribute is attached. Returns (sret) are unaffected: sret is
// correct on both targets.
func (g *llvmGenerator) targetUsesByvalAggregateArgs() bool {
	t := strings.ToLower(strings.TrimSpace(g.requestedTargetTriple))
	if t == "" {
		// Native build: tuned for the host (see llvm_target.go).
		return runtime.GOARCH != "arm64"
	}
	return !strings.Contains(t, "arm64") && !strings.Contains(t, "aarch64")
}

// aggregateMemoryClassThresholdBytes is the size at/above which an aggregate is
// passed/returned by pointer (byval/sret) under Elisa's INTERNAL calling
// convention. It is set high enough that only genuinely large aggregates are
// affected; small/medium structs keep the first-class lowering that internal
// call emitters (e.g. the concurrency runtime's parallel-chunk structs) assume.
const aggregateMemoryClassThresholdBytes = 1024

// cAbiAggregateMemoryClassThresholdBytes is the threshold under the platform C
// ABI: both arm64 AAPCS and x86-64 SysV pass aggregates LARGER than 16 bytes via
// memory (sret returns / indirect args). This is required for FFI — calling C /
// Objective-C functions that take or return such structs by value (e.g. CMTime,
// 24 bytes). It applies only at the C-ABI boundary (extern/@callconv(c) functions and
// call_as indirect calls, identified by CallConv == "c"), so Elisa-internal
// calls are completely unaffected.
const cAbiAggregateMemoryClassThresholdBytes = 17

// funcTypeIsCABI reports whether a function type uses the C calling convention,
// i.e. its parameter/return aggregate lowering must follow the platform C ABI.
func funcTypeIsCABI(fn *semantic.FuncType) bool {
	return fn != nil && fn.CallConv == "c"
}

// aggregateArgUsesByval reports whether memory-class aggregate ARGUMENTS carry
// the LLVM "byval" attribute. Internal calls always use byval (caller and callee
// agree, so it is self-consistent). At the C-ABI boundary, x86-64 SysV uses byval
// but arm64 passes a plain indirect pointer (matching clang) — see
// targetUsesByvalAggregateArgs.
func (g *llvmGenerator) aggregateArgUsesByval(cabi bool) bool {
	return !cabi || g.targetUsesByvalAggregateArgs()
}

// aggregateIsMemoryClass reports memory-class under the internal ABI (the common
// case). C-ABI call/def sites use aggregateIsMemoryClassABI with cabi=true.
func (g *llvmGenerator) aggregateIsMemoryClass(t semantic.Type) bool {
	return g.aggregateIsMemoryClassABI(t, false)
}

// aggregateIsMemoryClassABI reports whether a type is an aggregate passed/returned
// by pointer (byval/sret). The threshold depends on whether the surrounding
// function uses the C ABI: this is the single source of truth shared by
// function-type lowering, attribute application, the callee prologue, and call
// sites, so all four stay consistent for a given function type.
func (g *llvmGenerator) aggregateIsMemoryClassABI(t semantic.Type, cabi bool) bool {
	if g == nil || t == nil {
		return false
	}
	if !semanticTypeIsAggregate(t) {
		return false
	}
	size, err := g.abiSizeOfType(t)
	if err != nil {
		return false
	}
	var threshold uint64 = aggregateMemoryClassThresholdBytes
	if cabi {
		threshold = cAbiAggregateMemoryClassThresholdBytes
	}
	return size >= threshold
}

// funcAbiLayout describes the leading hidden parameters of a lowered function:
// an error-union out-pointer and/or an sret out-pointer for a large aggregate
// return. Explicit params follow, in order, starting at paramBase().
type funcAbiLayout struct {
	errorUnionOut  bool
	externErrorRet cAbiRetPlan
	sret           bool
	sretType       llvm.TypeRef
}

func (l funcAbiLayout) paramBase() int {
	base := 0
	if l.errorUnionOut {
		base++
	}
	if l.sret {
		base++
	}
	return base
}

// sretParamPos returns the LLVM parameter position of the sret pointer (after
// any error-union out-param), or -1 if there is no sret param.
func (l funcAbiLayout) sretParamPos() int {
	if !l.sret {
		return -1
	}
	if l.errorUnionOut && !l.externErrorRet.sret {
		return 1
	}
	return 0
}

func (g *llvmGenerator) computeFuncAbiLayout(fn *semantic.FuncType) (funcAbiLayout, error) {
	if fn == nil {
		return funcAbiLayout{}, nil
	}
	union, eu := nonVoidErrorUnion(fn.Return)
	layout := funcAbiLayout{errorUnionOut: eu}
	if eu && fn.IsNativeExtern {
		statusType, err := g.lowerType(union.Errors)
		if err != nil {
			return layout, err
		}
		if llvm.GetTypeKind(statusType) == llvm.StructTypeKind {
			plan, err := g.cAbiClassifyAggregateRet(statusType)
			if err != nil {
				return layout, err
			}
			layout.externErrorRet = plan
			layout.sret = plan.sret
			layout.sretType = statusType
		}
	}
	if !eu && g.aggregateIsMemoryClassABI(fn.Return, funcTypeIsCABI(fn)) {
		t, err := g.lowerType(fn.Return)
		if err != nil {
			return layout, err
		}
		layout.sret = true
		layout.sretType = t
	}
	return layout, nil
}

// applyAggregateAbiAttrs adds the sret/byval type attributes implied by the
// function type to a freshly-created LLVM function value.
func (g *llvmGenerator) applyAggregateAbiAttrs(fn llvm.ValueRef, fnType *semantic.FuncType) {
	if fn == nil || fnType == nil {
		return
	}
	layout, err := g.computeFuncAbiLayout(fnType)
	if err != nil {
		return
	}
	if layout.sret {
		// sret attribute index = sretParamPos + 1.
		g.addFuncTypeAttr(fn, llvm.Unsigned(layout.sretParamPos()+1), "sret", layout.sretType)
	}
	// noalias on the eligible mutable-ref subset is independent of the byval ABI
	// lowering below, so apply it first (it must hold on arm64, where byval is skipped).
	g.applyMutableRefNoaliasAttrs(fn, fnType, layout.paramBase())
	cabi := funcTypeIsCABI(fnType)
	// At the C-ABI boundary on arm64, memory-class args are plain indirect
	// pointers (no byval attribute); only x86-64 SysV (and all internal calls)
	// use byval. The pointer parameter type and caller-side copy happen regardless.
	if !g.aggregateArgUsesByval(cabi) {
		return
	}
	base := layout.paramBase()
	for i, param := range fnType.Params {
		if !g.aggregateIsMemoryClassABI(param, cabi) {
			continue
		}
		ty, err := g.lowerType(param)
		if err != nil {
			continue
		}
		g.addFuncByvalAttr(fn, base+externViewLLVMParamPos(fnType, i), ty)
	}
}

// convertByvalArgs replaces memory-class aggregate argument values with
// pointers to (memcpy-filled) stack temporaries, so they can be passed byval.
// Returns the (possibly rewritten) args and a map of arg-index -> aggregate
// LLVM type for the args that became byval pointers.
func (s *functionState) convertByvalArgs(funcType *semantic.FuncType, args []llvm.ValueRef) ([]llvm.ValueRef, map[int]llvm.TypeRef, error) {
	out := make([]llvm.ValueRef, len(args))
	copy(out, args)
	cabi := funcTypeIsCABI(funcType)
	var byval map[int]llvm.TypeRef
	for i := 0; i < len(funcType.Params) && i < len(args); i++ {
		if !s.g.aggregateIsMemoryClassABI(funcType.Params[i], cabi) {
			continue
		}
		ty, err := s.g.lowerType(funcType.Params[i])
		if err != nil {
			return nil, nil, err
		}
		tmp, err := s.createTempStorage("byval.arg", funcType.Params[i])
		if err != nil {
			return nil, nil, err
		}
		if err := s.storeValue(tmp, args[i], funcType.Params[i], "byval.arg"); err != nil {
			return nil, nil, err
		}
		out[i] = tmp
		if byval == nil {
			byval = map[int]llvm.TypeRef{}
		}
		byval[i] = ty
	}
	return out, byval, nil
}

func semanticTypeIsAggregate(t semantic.Type) bool {
	switch t.(type) {
	case *semantic.StructType, *semantic.ArrayType, *semantic.EnumType,
		*semantic.TupleType, *semantic.OptionalType:
		return true
	default:
		return false
	}
}

// LLVM attribute index helpers: index 0 is the return value, params are 1-based.
func llvmParamAttrIndex(llvmParamPos int) llvm.Unsigned {
	return llvm.Unsigned(llvmParamPos + 1)
}

func (g *llvmGenerator) addFuncByvalAttr(fn llvm.ValueRef, llvmParamPos int, ty llvm.TypeRef) {
	g.addFuncTypeAttr(fn, llvmParamAttrIndex(llvmParamPos), "byval", ty)
}

func (g *llvmGenerator) addFuncEnumAttr(fn llvm.ValueRef, llvmParamPos int, name string) {
	if fn == nil {
		return
	}
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	llvm.AddFuncEnumAttr(fn, llvmParamAttrIndex(llvmParamPos), g.context, nameC, llvm.Size(len(name)))
}

// pointeeEligibleForNoalias reports whether a `mutable T&` parameter whose pointee
// is `elem` belongs to the subset for which `noalias` is sound to stamp.
//
// Limited to scalar (numeric) pointees. Darray references are deliberately excluded:
// checker/runtime code commonly forwards the same mutable darray through nested calls,
// so an ABI-level noalias promise would be unsound even though the source borrow checker
// permits those internal forwarding patterns. Struct/enum/view/void pointees are EXCLUDED:
// still have open laundering residuals (field-rebind, nested carriers) and `void&`
// is the type-erased aliasing escape hatch the trusted runtime relies on.
func pointeeEligibleForNoalias(elem semantic.Type) bool {
	if elem == nil {
		return false
	}
	if semantic.IsNumericType(elem) {
		return true
	}
	return false
}

// applyMutableRefNoaliasAttrs stamps LLVM `noalias` on the eligible subset of
// `mutable T&` parameters unless the promise is withdrawn (ELISACORE_MAY_ALIAS).
//
// Soundness rests on the aliasing checker rejecting two live mutable scalar references to
// the same storage. Darray refs are excluded because internal forwarding can preserve the
// same darray across nested calls.
func (g *llvmGenerator) applyMutableRefNoaliasAttrs(fn llvm.ValueRef, fnType *semantic.FuncType, base int) {
	if fn == nil || fnType == nil || !g.noaliasMutableRefs {
		return
	}
	// At the C-ABI boundary, and at a plain `extern` whose callee may be native C,
	// the callee is foreign code that may legitimately alias its pointer args; never
	// promise restrict across it.
	if funcTypeIsCABI(fnType) || fnType.IsNativeExtern {
		return
	}
	for i, param := range fnType.Params {
		rt, ok := param.(*semantic.RefType)
		if !ok || rt == nil || !rt.Mutable {
			continue
		}
		if !pointeeEligibleForNoalias(rt.Elem) {
			continue
		}
		g.addFuncEnumAttr(fn, base+externViewLLVMParamPos(fnType, i), "noalias")
	}
}

func (g *llvmGenerator) addFuncSretAttr(fn llvm.ValueRef, ty llvm.TypeRef) {
	// sret applies to the (prepended) first parameter, attribute index 1.
	g.addFuncTypeAttr(fn, 1, "sret", ty)
}

func (g *llvmGenerator) addFuncTypeAttr(fn llvm.ValueRef, index llvm.Unsigned, name string, ty llvm.TypeRef) {
	if fn == nil || ty == nil {
		return
	}
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	llvm.AddFuncTypeAttr(fn, index, g.context, nameC, llvm.Size(len(name)), ty)
}

func (s *functionState) addCallByvalAttr(call llvm.ValueRef, llvmParamPos int, ty llvm.TypeRef) {
	s.addCallTypeAttr(call, llvmParamAttrIndex(llvmParamPos), "byval", ty)
}

func (s *functionState) addCallSretAttr(call llvm.ValueRef, ty llvm.TypeRef) {
	s.addCallTypeAttr(call, 1, "sret", ty)
}

func (s *functionState) addCallTypeAttr(call llvm.ValueRef, index llvm.Unsigned, name string, ty llvm.TypeRef) {
	if call == nil || ty == nil || s == nil || s.g == nil {
		return
	}
	nameC := llvm.CString(name)
	defer llvm.Free(unsafe.Pointer(nameC))
	llvm.AddCallTypeAttr(call, index, s.g.context, nameC, llvm.Size(len(name)), ty)
}
