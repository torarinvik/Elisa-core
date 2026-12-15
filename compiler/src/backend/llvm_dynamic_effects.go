//go:build cgo

package backend

import (
	"fmt"
	"slices"
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/backend/llvmnative/resumableeffects"
	"elisacore/src/semantic"
)

// A concrete method may need fewer operations than the protocol promises.
// Adapt only that case. Exact matches keep the original method pointer.
func (g *llvmGenerator) dynamicEffectAdapter(target llvm.ValueRef, actual, slot *semantic.FuncType, resumable bool) (llvm.ValueRef, *semantic.FuncType, error) {
	if slices.Equal(actual.ImplicitParamNames, slot.ImplicitParamNames) && (!resumable || g.suspendedFunctions[target]) {
		return target, actual, nil
	}
	explicit := actual.ExplicitParamCount
	if explicit != slot.ExplicitParamCount || len(actual.RegionParams) != 0 || actual.Variadic {
		return nil, nil, fmt.Errorf("incompatible effect argument layout for %s", actual.Name)
	}
	signature := *actual
	signature.Params = append(slices.Clone(actual.Params[:explicit]), slot.Params[explicit:]...)
	signature.ImplicitParamNames = slot.ImplicitParamNames
	layout, err := g.computeFuncAbiLayout(actual)
	if err != nil {
		return nil, nil, err
	}
	prefix := layout.paramBase()
	indices := make([]int, prefix+len(actual.Params))
	for index := range indices[:prefix+explicit] {
		indices[index] = index
	}
	for index, name := range actual.ImplicitParamNames {
		position := slices.Index(slot.ImplicitParamNames, name)
		if position < 0 {
			return nil, nil, fmt.Errorf("dynamic slot for %s does not provide %s", actual.Name, name)
		}
		indices[prefix+explicit+index] = prefix + explicit + position
	}

	name := "dyn.effects." + llvm.ValueName(target)
	if resumable {
		name = "dyn.resume.adapter." + llvm.ValueName(target)
		if existing := llvm.GetNamedFunction(g.module, cStringFree(name)); existing != nil {
			return existing, &signature, nil
		}
	}
	adapter, err := g.addFunction(name, &signature)
	if err != nil {
		return nil, nil, err
	}
	llvm.SetLinkage(adapter, llvm.PrivateLinkage)
	builder := llvm.CreateBuilderInContext(g.context)
	defer llvm.DisposeBuilder(builder)
	llvm.PositionBuilderAtEnd(builder, llvm.AppendBasicBlockInContext(g.context, adapter, cStringFree("entry")))
	state := functionState{g: g, builder: builder, fnValue: adapter}
	operands := make([]llvm.ValueRef, len(indices))
	for index, incoming := range indices {
		operands[index] = llvm.GetParam(adapter, llvm.Unsigned(incoming))
	}
	targetType := llvm.GlobalGetValueType(target)
	returnsVoid := llvm.GetTypeKind(llvm.GetReturnType(targetType)) == llvm.VoidTypeKind
	label := "result"
	if returnsVoid {
		label = ""
	}
	result := state.buildTypedCall(targetType, target, operands, label, actual)
	if layout.sret {
		state.addCallSretAttr(result, layout.sretType)
	}
	cabi := funcTypeIsCABI(actual)
	if g.aggregateArgUsesByval(cabi) {
		for index, parameter := range actual.Params {
			if g.aggregateIsMemoryClassABI(parameter, cabi) {
				lowered, err := g.lowerType(parameter)
				if err != nil {
					return nil, nil, err
				}
				state.addCallByvalAttr(result, prefix+index, lowered)
			}
		}
	}
	if resumable {
		g.markProtocolResumable(adapter)
		for _, call := range resumableeffects.SuspendingCalls(unsafe.Pointer(adapter)) {
			if err := state.guardSuspension(call, suspensionCleanup{}); err != nil {
				return nil, nil, err
			}
		}
	}
	if returnsVoid {
		llvm.BuildRetVoid(builder)
	} else {
		llvm.BuildRet(builder, result)
	}
	return adapter, &signature, nil
}
