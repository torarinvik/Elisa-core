//go:build cgo

package backend

import (
	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
	"slices"
)

// After the direct slots each method has an adapter and a result byte
// count. The adapter receives the receiver, then input addresses, then
// caller-owned output storage. Hidden values never need a runtime type tag.
func (g *llvmGenerator) hiddenSignature(count int) llvm.TypeRef {
	params := make([]llvm.TypeRef, count)
	for i := range params {
		params[i] = llvm.PointerTypeInContext(g.context, 0)
	}
	return llvm.FunctionType(llvm.VoidTypeInContext(g.context), llvmTypeSlicePtr(params), llvm.Unsigned(count), 0)
}

func (g *llvmGenerator) hiddenAdapter(target llvm.ValueRef, f *semantic.FuncType) (llvm.ValueRef, llvm.ValueRef, error) {
	union, fallible := nonVoidErrorUnion(f.Return)
	arity := len(f.Params) + 1
	if fallible {
		arity++
	}
	fn := llvm.AddFunction(g.module, cStringFree("dyn.open."+llvm.ValueName(target)), g.hiddenSignature(arity))
	llvm.SetLinkage(fn, llvm.PrivateLinkage)
	b := llvm.CreateBuilderInContext(g.context)
	defer llvm.DisposeBuilder(b)
	llvm.PositionBuilderAtEnd(b, llvm.AppendBasicBlockInContext(g.context, fn, cStringFree("entry")))
	s := functionState{g: g, builder: b, fnValue: fn}
	args := []llvm.ValueRef{llvm.GetParam(fn, 0)}
	for i, t := range f.Params[1:] {
		layout, err := g.lowerType(t)
		if err != nil {
			return nil, nil, err
		}
		input := llvm.BuildLoad2(b, layout, llvm.GetParam(fn, llvm.Unsigned(i+1)), cStringFree("input"))
		llvm.SetAlignment(input, 1)
		args = append(args, input)
	}
	// The payload must outlive the adapter. Forward caller storage and
	// write only the status to the last operand.
	var payload llvm.ValueRef
	if fallible {
		payload = llvm.GetParam(fn, llvm.Unsigned(len(args)))
	}
	result, _, err := s.emitResolvedCallInner(target, f, true, args, nil, payload)
	if err != nil {
		return nil, nil, err
	}
	if fallible {
		result = llvm.BuildExtractValue(b, result, 0, cStringFree("status"))
	}
	size := llvm.UnsignedLongLong(0)
	if !isVoidType(f.Return) {
		// The status layout is visible to both sides. The caller needs
		// the byte count of the potentially opaque success value.
		layout := llvm.TypeOf(result)
		if fallible {
			layout, err = g.lowerType(union.Value)
			if err != nil {
				return nil, nil, err
			}
		}
		size = llvm.ABISizeOfType(g.targetData, layout)
		store := llvm.BuildStore(b, result, llvm.GetParam(fn, llvm.Unsigned(arity-1)))
		llvm.SetAlignment(store, 1)
	}
	llvm.BuildRetVoid(b)
	return fn, llvm.ConstIntToPtr(llvm.ConstInt(llvm.Int64TypeInContext(g.context), size, 0), llvm.PointerTypeInContext(g.context, 0)), nil
}

func (s *functionState) emitHiddenCall(call *ast.CallExpr, field *ast.FieldExpr, data, table llvm.ValueRef, slot int) (llvm.ValueRef, semantic.Type, error) {
	g, b := s.g, s.builder
	ptr := llvm.PointerTypeInContext(g.context, 0)
	load := func(i int) llvm.ValueRef {
		idx := llvm.ConstInt(llvm.Int32TypeInContext(g.context), llvm.UnsignedLongLong(i), 0)
		addr := llvm.BuildGEP2(b, ptr, table, &idx, 1, cStringFree("dyn.entry"))
		return llvm.BuildLoad2(b, ptr, addr, cStringFree("dyn.slot"))
	}
	signature := s.exprType(field).(*semantic.FuncType)
	args := []llvm.ValueRef{data}
	for i, arg := range backendLoweredCallArgsForFunc(call, signature) {
		v, _, err := s.emitCallArg(arg, signature.Params[i], signature, i)
		if err != nil {
			return nil, nil, err
		}
		if _, hidden := signature.Params[i].(*semantic.AssociatedTypeProjection); !hidden {
			addr, err := s.createTempStorage("dyn.input", signature.Params[i])
			if err != nil {
				return nil, nil, err
			}
			llvm.BuildStore(b, v, addr)
			v = addr
		}
		args = append(args, v)
	}
	t := signature.Return
	_, hidden := t.(*semantic.AssociatedTypeProjection)
	union, fallible := nonVoidErrorUnion(t)
	var payload llvm.ValueRef
	out := llvm.ConstNull(ptr)
	var layout llvm.TypeRef
	allocateState := func() llvm.ValueRef {
		if buffer := s.hiddenLoopOutputs[call]; buffer != nil {
			return buffer
		}
		return s.hiddenStorage(load(slot + 1))
	}
	if hidden {
		out = allocateState()
	} else if fallible {
		var err error
		if _, projected := union.Value.(*semantic.AssociatedTypeProjection); projected {
			// The adapter writes the concrete bytes. The error union
			// stores the address of the erased value, itself a pointer.
			storage := allocateState()
			args = append(args, storage)
			payload, err = s.createTempStorage("dyn.payload", union.Value)
			if err != nil {
				return nil, nil, err
			}
			llvm.BuildStore(b, storage, payload)
		} else {
			payload, err = s.emitStackTempZeroed(union.Value, "dyn.payload")
			if err != nil {
				return nil, nil, err
			}
			args = append(args, payload)
		}
		layout, err = g.lowerType(union.Errors)
		if err != nil {
			return nil, nil, err
		}
		out, err = s.createTempStorage("dyn.status", union.Errors)
		if err != nil {
			return nil, nil, err
		}
	} else if !isVoidType(t) {
		var err error
		layout, err = g.lowerType(t)
		if err != nil {
			return nil, nil, err
		}
		out, err = s.createTempStorage("dyn.result", t)
		if err != nil {
			return nil, nil, err
		}
	}
	args = append(args, out)
	var emptyName llvm.Char
	llvm.BuildCall2(b, g.hiddenSignature(len(args)), load(slot), llvmValueSlicePtr(args), llvm.Unsigned(len(args)), &emptyName)
	if hidden {
		return out, t, nil
	}
	if isVoidType(t) {
		return nil, t, nil
	}
	value := llvm.BuildLoad2(b, layout, out, cStringFree("dyn.value"))
	if fallible {
		descriptor, err := s.buildErrorUnionValueFromPointer(union, value, payload)
		return descriptor, t, err
	}
	return value, t, nil
}

// Only an open existential needs runtime-sized temporary storage.
// Restore after the last use, including cleanups, of all values in scope.
func (s *functionState) saveHiddenStorage(t semantic.Type) llvm.ValueRef {
	record, ok := t.(*semantic.StructType)
	if !ok || record.Dynamic == nil || !record.Dynamic.Hidden {
		return nil
	}
	fn := s.stackIntrinsic("llvm.stacksave")
	return llvm.BuildCall2(s.builder, llvm.GlobalGetValueType(fn), fn, nil, 0, cStringFree("dyn.stack"))
}

func (s *functionState) restoreHiddenStorage(mark llvm.ValueRef) {
	if mark == nil {
		return
	}
	fn := s.stackIntrinsic("llvm.stackrestore")
	var empty llvm.Char
	llvm.BuildCall2(s.builder, llvm.GlobalGetValueType(fn), fn, &mark, 1, &empty)
}

func (s *functionState) stackIntrinsic(name string) llvm.ValueRef {
	id := llvm.LookupIntrinsicID(cStringFree(name), llvm.Size(len(name)))
	ptr := llvm.PointerTypeInContext(s.g.context, 0)
	return llvm.GetIntrinsicDeclaration(s.g.module, id, &ptr, 1)
}

func (s *functionState) hiddenStorage(encoded llvm.ValueRef) llvm.ValueRef {
	b, g := s.builder, s.g
	size := llvm.BuildPtrToInt(b, encoded, llvm.Int64TypeInContext(g.context), cStringFree("dyn.size"))
	storage := llvm.BuildArrayAlloca(b, llvm.Int8TypeInContext(g.context), size, cStringFree("dyn.state"))
	llvm.SetAlignment(storage, 16)
	return storage
}

// Reserve one destination per direct recurrence. The adapter loads its input
// before writing the destination, so the next iteration can reuse it. Keep
// the initial value separate, and decline bodies that could retain aliases.
func (s *functionState) hiddenRangeOutputs(body []ast.Stmt) (map[*ast.CallExpr]llvm.ValueRef, error) {
	var calls []*ast.CallExpr
	for _, stmt := range body {
		if expr, ok := stmt.(*ast.ExprStmt); ok {
			if call, ok := expr.Expr.(*ast.CallExpr); ok && len(call.Args) == 0 {
				continue
			}
		}
		update, ok := stmt.(*ast.AssignStmt)
		if !ok {
			return nil, nil
		}
		target, ok := update.Target.(*ast.Ident)
		if !ok {
			return nil, nil
		}
		call, ok := update.Value.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return nil, nil
		}
		input, ok := call.Args[0].(*ast.Ident)
		if !ok || input.Name != target.Name {
			return nil, nil
		}
		field, ok := call.Func.(*ast.FieldExpr)
		if !ok {
			return nil, nil
		}
		if _, ok := field.Object.(*ast.Ident); !ok {
			return nil, nil
		}
		owner, ok := s.exprType(field.Object).(*semantic.StructType)
		if !ok || owner.Dynamic == nil || !owner.Dynamic.Hidden {
			return nil, nil
		}
		if _, ok := s.exprType(call).(*semantic.AssociatedTypeProjection); !ok {
			return nil, nil
		}
		calls = append(calls, call)
	}
	if len(calls) == 0 {
		return nil, nil
	}
	outputs := make(map[*ast.CallExpr]llvm.ValueRef, len(calls))
	for _, call := range calls {
		field := call.Func.(*ast.FieldExpr)
		owner := s.exprType(field.Object).(*semantic.StructType)
		protocol := s.g.result.StaticInterfaces[owner.Dynamic.Name]
		slot, _ := slices.BinarySearch(protocol.DynamicSlots(), field.Field)
		pair, _, err := s.emitExpr(field.Object, nil)
		if err != nil {
			return nil, err
		}
		table := llvm.BuildExtractValue(s.builder, pair, 1, cStringFree("dyn.table"))
		ptr := llvm.PointerTypeInContext(s.g.context, 0)
		index := llvm.ConstInt(llvm.Int32TypeInContext(s.g.context), llvm.UnsignedLongLong(len(protocol.Methods)+2*slot+1), 0)
		addr := llvm.BuildGEP2(s.builder, ptr, table, &index, 1, cStringFree("dyn.entry"))
		outputs[call] = s.hiddenStorage(llvm.BuildLoad2(s.builder, ptr, addr, cStringFree("dyn.size.slot")))
	}
	return outputs, nil
}

// Restrict temporary lifetimes only when every arm is a value expression.
// In particular, a block assigning to an outer accumulator may retain the
// address of a hidden result past the join, even if the join itself is scalar.
func hiddenValueExpression(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.Ident, *ast.IntLit, *ast.FloatLit, *ast.BoolLit:
		return true
	case *ast.UnaryExpr:
		return hiddenValueExpression(n.Operand)
	case *ast.CallExpr:
		field, ok := n.Func.(*ast.FieldExpr)
		if !ok {
			return false
		}
		if _, ok := field.Object.(*ast.Ident); !ok {
			return false
		}
		for _, arg := range n.Args {
			if !hiddenValueExpression(arg) {
				return false
			}
		}
		return true
	case *ast.CatchExpr:
		if !hiddenValueExpression(n.Value) || !hiddenValueArm(n.Success) {
			return false
		}
		for _, arm := range n.Arms {
			if !hiddenValueArm(arm) {
				return false
			}
		}
		return true
	}
	return false
}

func hiddenValueArm(arm ast.CatchArm) bool {
	if arm.Guard != nil || len(arm.Body) != 1 {
		return false
	}
	tail, ok := arm.Body[0].(*ast.ExprStmt)
	return ok && hiddenValueExpression(tail.Expr)
}

func (s *functionState) saveHiddenCatch(expr *ast.CatchExpr) llvm.ValueRef {
	call, ok := expr.Value.(*ast.CallExpr)
	if !ok || !isNumericType(s.exprType(expr)) {
		return nil
	}
	field, ok := call.Func.(*ast.FieldExpr)
	if !ok {
		return nil
	}
	receiver, ok := s.exprType(field.Object).(*semantic.StructType)
	if !ok || receiver.Dynamic == nil || !receiver.Dynamic.Hidden || !hiddenValueExpression(expr) {
		return nil
	}
	return s.saveHiddenStorage(receiver)
}
