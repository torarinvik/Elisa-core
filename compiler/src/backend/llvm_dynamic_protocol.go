//go:build cgo

package backend

import (
	"fmt"
	"slices"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// Each concrete implementation shares one immutable table in this module.
// Its slots point directly at the existing methods, which already take a
// pointer as their first argument. No thunk or receiver copy is necessary.
func (g *llvmGenerator) dynamicTable(dynamic *semantic.DynamicProtocol, receiver semantic.Type) (llvm.ValueRef, error) {
	protocol := dynamic.Name
	impl, ok := semantic.LookupStaticImpl(g.result.StaticImpls, protocol, receiver)
	if !ok {
		return nil, fmt.Errorf("missing implementation of %s for %s", protocol, receiver)
	}
	name := cStringFree("dyn.table." + semantic.StaticImplLookupKey(protocol, receiver))
	if table := llvm.GetNamedGlobal(g.module, name); table != nil {
		return table, nil
	}
	slots := g.result.StaticInterfaces[protocol].DynamicSlots()
	functions := make([]llvm.ValueRef, len(slots))
	signatures := make([]*semantic.FuncType, len(slots))
	for i, slot := range slots {
		sym := impl.Methods[slot]
		if sym == nil {
			return nil, fmt.Errorf("missing method %s.%s", protocol, slot)
		}
		signature := sym.Type.(*semantic.FuncType)
		fn, err := g.ensureFunctionDeclared(sym.Name, signature)
		if err != nil {
			return nil, err
		}
		functions[i], signatures[i], err = g.dynamicEffectAdapter(fn, signature, dynamic.Methods[slot], false)
		if err != nil {
			return nil, err
		}
	}
	ptr := llvm.PointerTypeInContext(g.context, 0)
	if len(g.result.StaticInterfaces[protocol].AssociatedTypes) > 0 {
		for i := range slots {
			adapter, size, err := g.hiddenAdapter(functions[i], signatures[i], false)
			if err != nil {
				return nil, err
			}
			functions = append(functions, adapter, size)
		}
	}
	coroutines := make([]llvm.ValueRef, len(slots))
	var hiddenCoroutines []llvm.ValueRef
	if len(g.result.StaticInterfaces[protocol].AssociatedTypes) > 0 {
		hiddenCoroutines = make([]llvm.ValueRef, len(slots))
	}
	hasCoroutines := false
	for index, slot := range slots {
		slotType := dynamic.Methods[slot]
		if !protocolHasCallbacks(slotType) {
			coroutines[index] = llvm.ConstNull(ptr)
			if hiddenCoroutines != nil {
				hiddenCoroutines[index] = llvm.ConstNull(ptr)
			}
			continue
		}
		symbol := impl.Methods[slot]
		actual := symbol.Type.(*semantic.FuncType)
		method, err := g.ensureFunctionDeclared(symbol.Name, actual)
		if err != nil {
			return nil, err
		}
		body, abi, err := g.dynamicCoroutineMethod(symbol, method, actual, slotType)
		if err != nil {
			return nil, err
		}
		coroutines[index], hasCoroutines = g.protocolCoroutineEntry(body), true
		if hiddenCoroutines != nil {
			adapter, _, err := g.hiddenAdapter(body, abi, true)
			if err != nil {
				return nil, err
			}
			hiddenCoroutines[index] = g.protocolCoroutineEntry(adapter)
		}
	}
	if hasCoroutines {
		functions = append(functions, coroutines...)
		functions = append(functions, hiddenCoroutines...)
	}
	count := llvm.Uint64(len(functions))
	table := llvm.AddGlobal(g.module, llvm.ArrayType2(ptr, count), name)
	llvm.SetInitializer(table, llvm.ConstArray2(ptr, llvmValueSlicePtr(functions), count))
	llvm.SetGlobalConstant(table, 1)
	llvm.SetLinkage(table, llvm.PrivateLinkage)
	return table, nil
}

func (s *functionState) emitDynamicPack(call *ast.CallExpr) (llvm.ValueRef, semantic.Type, error) {
	typ := s.exprType(call)
	protocol, ok := semantic.DynamicProtocolOf(typ)
	if !ok {
		return nil, nil, fmt.Errorf("missing dynamic protocol type")
	}
	value, actual, err := s.emitExpr(call.Args[0], nil)
	if err != nil {
		return nil, nil, err
	}
	dynamic := typ.(*semantic.StructType).Dynamic
	var destroy llvm.ValueRef
	ref, ok := actual.(*semantic.RefType)
	if dynamic.Owned {
		target := actual
		if ok {
			target = ref.Elem
		}
		destroy, err = s.g.dynamicDestructor(target, dynamic.Destructor)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			storage, err := s.createTempStorage("dyn.owned", actual)
			if err != nil {
				return nil, nil, err
			}
			if err := s.storeValue(storage, value, actual, "dyn.owned"); err != nil {
				return nil, nil, err
			}
			value = storage
			ref, ok = &semantic.RefType{Elem: actual}, true
		}
	}
	if !ok {
		return nil, nil, fmt.Errorf("expected borrowed receiver for %s", protocol)
	}
	table, err := s.g.dynamicTable(dynamic, ref.Elem)
	if err != nil {
		return nil, nil, err
	}
	layout, err := s.g.lowerType(typ)
	if err != nil {
		return nil, nil, err
	}
	pair := llvm.BuildInsertValue(s.builder, llvm.GetUndef(layout), value, 0, cStringFree("dyn.receiver"))
	pair = llvm.BuildInsertValue(s.builder, pair, table, 1, cStringFree("dyn.pack"))
	if dynamic.Owned {
		pair = llvm.BuildInsertValue(s.builder, pair, destroy, 2, cStringFree("dyn.destroy"))
	}
	return pair, typ, nil
}

func (s *functionState) emitDynamicMethod(call *ast.CallExpr, field *ast.FieldExpr, protocol string) (llvm.ValueRef, semantic.Type, error) {
	p := s.g.result.StaticInterfaces[protocol]
	slot, ok := slices.BinarySearch(p.DynamicSlots(), field.Field)
	if !ok {
		return nil, nil, fmt.Errorf("unknown dynamic method %s.%s", protocol, field.Field)
	}
	pair, _, err := s.emitExpr(field.Object, nil)
	if err != nil {
		return nil, nil, err
	}
	data := llvm.BuildExtractValue(s.builder, pair, 0, cStringFree("dyn.data"))
	table := llvm.BuildExtractValue(s.builder, pair, 1, cStringFree("dyn.table"))
	dynamic := s.exprType(field.Object).(*semantic.StructType).Dynamic
	signature := dynamic.Methods[field.Field]
	suspensions := make(map[ast.Expr]*semantic.Symbol)
	for _, argument := range call.ResolvedImplicitArgs {
		if symbol := s.protocolSuspensionSymbol(argument); symbol != nil {
			suspensions[argument] = symbol
		}
	}
	resumable := len(suspensions) != 0
	if resumable && len(suspensions) != len(signature.ImplicitParamNames) {
		return nil, nil, fmt.Errorf("resumable protocol call requires coroutine entries for every operation")
	}
	ordinarySlots := len(p.Methods)
	if len(p.AssociatedTypes) != 0 {
		ordinarySlots += 2 * len(p.Methods)
	}
	if dynamic.Hidden {
		coroutineSlot := -1
		if resumable {
			coroutineSlot = ordinarySlots + len(p.Methods) + slot
		}
		return s.emitHiddenCall(call, field, data, table, len(p.Methods)+2*slot, coroutineSlot, suspensions)
	}
	if resumable {
		slot += ordinarySlots
	}
	ptr := llvm.PointerTypeInContext(s.g.context, 0)
	index := llvm.ConstInt(llvm.Int32TypeInContext(s.g.context), llvm.UnsignedLongLong(slot), 0)
	address := llvm.BuildGEP2(s.builder, ptr, table, &index, 1, cStringFree("dyn.slot"))
	method := llvm.BuildLoad2(s.builder, ptr, address, cStringFree("dyn.method"))
	args := []llvm.ValueRef{data}
	for i, arg := range backendLoweredCallArgsForFunc(call, signature) {
		if symbol := suspensions[arg]; symbol != nil {
			operation, err := s.coroutineOperation(symbol)
			if err != nil {
				return nil, nil, err
			}
			args = append(args, operation)
			continue
		}
		v, _, err := s.emitCallArg(arg, signature.Params[i+1], signature, i+1)
		if err != nil {
			return nil, nil, err
		}
		args = append(args, v)
	}
	if resumable {
		return s.emitIndirectResumableCall(method, signature, args, nil)
	}
	// Slots hold plain method pointers, never tagged closure values.
	return s.emitResolvedCall(method, signature, true, args, nil)
}
