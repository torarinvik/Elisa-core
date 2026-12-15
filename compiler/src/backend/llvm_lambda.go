//go:build cgo

package backend

import (
	"fmt"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

type lambdaCaptureBinding struct {
	name    string
	binding valueBinding
}

func (g *llvmGenerator) ensureLambdaClosureType() (llvm.TypeRef, error) {
	const name = "ElisaCoreLambdaClosure"
	ty, err := g.ensureNamedStructType(name)
	if err != nil {
		return nil, err
	}
	if g.structBodies[name] {
		return ty, nil
	}
	ptrType := llvm.PointerTypeInContext(g.context, 0)
	fields := []llvm.TypeRef{ptrType, ptrType}
	llvm.StructSetBody(ty, llvmTypeSlicePtr(fields), llvm.Unsigned(len(fields)), 0)
	g.structBodies[name] = true
	return ty, nil
}

func (s *functionState) lambdaVoidRefType() *semantic.RefType {
	if s == nil || s.g == nil {
		return &semantic.RefType{}
	}
	if s.g.cachedVoidRefType == nil {
		s.g.cachedVoidRefType = &semantic.RefType{
			Elem:            s.g.namedType("void"),
			State:           semantic.RefStateNonNull,
			Storage:         semantic.RefStorageAny,
			ExplicitStorage: true,
		}
	}
	return s.g.cachedVoidRefType
}

func (s *functionState) lambdaClosureFunctionType(base *semantic.FuncType) *semantic.FuncType {
	if base == nil {
		return nil
	}
	params := make([]semantic.Type, 0, len(base.Params)+1)
	params = append(params, s.lambdaVoidRefType())
	params = append(params, base.Params...)
	return &semantic.FuncType{
		Name:               base.Name + "__lambda_closure",
		Params:             params,
		Return:             base.Return,
		Variadic:           base.Variadic,
		ExplicitParamCount: len(params),
	}
}

func (s *functionState) lambdaCaptureBindings(expr *ast.LambdaExpr) ([]lambdaCaptureBinding, error) {
	if s == nil || s.g == nil || s.g.result == nil || expr == nil {
		return nil, fmt.Errorf("missing lambda metadata")
	}
	info, ok := s.g.semanticReadView().LookupLambdas(expr)
	if !ok || info == nil || len(info.Captures) == 0 {
		return nil, nil
	}
	captures := make([]lambdaCaptureBinding, 0, len(info.Captures))
	for _, name := range info.Captures {
		binding, ok := s.lookupBinding(name)
		if !ok || binding.ptr == nil || binding.typ == nil {
			return nil, fmt.Errorf("missing lambda capture binding %q during LLVM lowering", name)
		}
		captures = append(captures, lambdaCaptureBinding{name: name, binding: binding})
	}
	return captures, nil
}

func (s *functionState) emitMallocBytes(byteCount uint64, name string) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	llvmSizeType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	mallocType := s.g.cachedRuntimeHelperType("malloc", func() *semantic.FuncType {
		return &semantic.FuncType{Name: "malloc", Params: []semantic.Type{usizeType}, Return: s.lambdaVoidRefType()}
	})
	callee, err := s.g.ensureFunctionDeclared("malloc", mallocType)
	if err != nil {
		return nil, err
	}
	llvmMallocType, err := s.g.lowerFunctionType(mallocType)
	if err != nil {
		return nil, err
	}
	sizeValue := llvm.ConstInt(llvmSizeType, llvm.UnsignedLongLong(byteCount), 0)
	return s.buildCall(llvmMallocType, callee, []llvm.ValueRef{sizeValue}, name), nil
}

func (s *functionState) emitLambdaEnvironment(captures []lambdaCaptureBinding, name string, stackBound bool) (llvm.ValueRef, llvm.TypeRef, error) {
	if len(captures) == 0 {
		return nil, nil, nil
	}
	fieldTypes := make([]llvm.TypeRef, 0, len(captures))
	for _, capture := range captures {
		fieldType, err := s.g.lowerType(capture.binding.typ)
		if err != nil {
			return nil, nil, err
		}
		fieldTypes = append(fieldTypes, fieldType)
	}
	envType := llvm.StructTypeInContext(s.g.context, llvmTypeSlicePtr(fieldTypes), llvm.Unsigned(len(fieldTypes)), 0)
	envPtr, err := s.allocateLambdaStorage(envType, name+".env", stackBound)
	if err != nil {
		return nil, nil, err
	}
	for i, capture := range captures {
		captureValue, err := s.loadValue(capture.binding.ptr, capture.binding.typ, name+"."+capture.name)
		if err != nil {
			return nil, nil, err
		}
		fieldPtr := llvm.BuildStructGEP2(s.builder, envType, envPtr, llvm.Unsigned(i), cStringFree(name+"."+capture.name+".ptr"))
		llvm.BuildStore(s.builder, captureValue, fieldPtr)
	}
	return envPtr, envType, nil
}

func (s *functionState) allocateLambdaStorage(layout llvm.TypeRef, name string, stackBound bool) (llvm.ValueRef, error) {
	if !stackBound {
		bytes, err := s.g.abiSizeOfLLVMType(layout)
		if err != nil {
			return nil, err
		}
		return s.emitMallocBytes(bytes, name)
	}
	// Allocate once per call site, including calls in loops. The synchronous
	// callee can borrow this environment for the duration of the call.
	builder := llvm.CreateBuilderInContext(s.g.context)
	defer llvm.DisposeBuilder(builder)
	entry := llvm.GetEntryBasicBlock(s.fnValue)
	if first := llvm.GetFirstInstruction(entry); first != nil {
		llvm.PositionBuilderBefore(builder, first)
	} else {
		llvm.PositionBuilderAtEnd(builder, entry)
	}
	return llvm.BuildAlloca(builder, layout, cStringFree(name)), nil
}

func (s *functionState) tagLambdaClosurePointer(ptr llvm.ValueRef, name string) (llvm.ValueRef, error) {
	usizeType := s.g.namedType("usize")
	llvmSizeType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	ptrType := llvm.PointerTypeInContext(s.g.context, 0)
	ptrInt := llvm.BuildPtrToInt(s.builder, ptr, llvmSizeType, cStringFree(name+".int"))
	taggedInt := llvm.BuildOr(s.builder, ptrInt, llvm.ConstInt(llvmSizeType, 1, 0), cStringFree(name+".tagged"))
	return llvm.BuildIntToPtr(s.builder, taggedInt, ptrType, cStringFree(name+".value")), nil
}

func (s *functionState) emitLambdaHelper(expr *ast.LambdaExpr, funcType *semantic.FuncType, captures []lambdaCaptureBinding, envType llvm.TypeRef, helperName string) (llvm.ValueRef, error) {
	if expr == nil || funcType == nil {
		return nil, fmt.Errorf("missing lambda expression metadata")
	}
	helperType := funcType
	hasEnv := len(captures) != 0
	if hasEnv {
		helperType = s.lambdaClosureFunctionType(funcType)
	}
	fnValue, err := s.g.ensureFunctionDeclared(helperName, helperType)
	if err != nil {
		return nil, err
	}
	s.g.setDefinedFunctionLinkage(helperName, fnValue, helperType)
	// The helper is used only inside its defining partition. Keeping it local
	// also prevents unrelated linked objects from defining the same name.
	if s.g.partSynthNS != "" {
		llvm.SetLinkage(fnValue, llvm.PrivateLinkage)
		if s.g.partLocalHelpers == nil {
			s.g.partLocalHelpers = make(map[string]bool)
		}
		s.g.partLocalHelpers[llvm.ValueName(fnValue)] = true
	}
	if llvm.CountBasicBlocks(fnValue) != 0 {
		return fnValue, nil
	}

	builder := llvm.CreateBuilderInContext(s.g.context)
	defer llvm.DisposeBuilder(builder)

	entry := llvm.AppendBasicBlockInContext(s.g.context, fnValue, cStringFree("entry"))
	llvm.PositionBuilderAtEnd(builder, entry)

	decl := &ast.FuncDecl{Name: helperName, Params: append([]ast.ParamDecl(nil), expr.Params...), Body: expr.Body}
	state := &functionState{
		g:       s.g,
		decl:    decl,
		fnValue: fnValue,
		fnType:  helperType,
		builder: builder,
	}

	layout, err := s.g.computeFuncAbiLayout(helperType)
	if err != nil {
		return nil, err
	}
	paramOffset := layout.paramBase()
	if paramOffset != 0 {
		state.resultSlot = llvm.GetParam(fnValue, 0)
		state.sretReturn = layout.sret
	}
	if hasEnv {
		envParam := llvm.GetParam(fnValue, llvm.Unsigned(paramOffset))
		for i, capture := range captures {
			fieldPtr := llvm.BuildStructGEP2(builder, envType, envParam, llvm.Unsigned(i), cStringFree(helperName+"."+capture.name+".env.ptr"))
			captureLLVMType, err := state.g.lowerType(capture.binding.typ)
			if err != nil {
				return nil, err
			}
			captureValue := llvm.BuildLoad2(builder, captureLLVMType, fieldPtr, cStringFree(helperName+"."+capture.name+".env"))
			alloca, err := state.createEntryAlloca(capture.name, capture.binding.typ)
			if err != nil {
				return nil, err
			}
			llvm.BuildStore(builder, captureValue, alloca)
			state.defineBinding(capture.name, valueBinding{ptr: alloca, typ: capture.binding.typ, mutable: capture.binding.mutable})
			state.bindPackedStoreValue(capture.binding.typ, captureValue)
		}
		paramOffset++
	}
	for i, param := range expr.Params {
		if i >= len(funcType.Params) {
			break
		}
		paramValue := llvm.GetParam(fnValue, llvm.Unsigned(i+paramOffset))
		if s.g.aggregateIsMemoryClassABI(funcType.Params[i], funcTypeIsCABI(helperType)) {
			// The parameter points to this call's own copy of the value.
			state.defineBinding(param.Name, valueBinding{ptr: paramValue, typ: funcType.Params[i], mutable: param.Mutable})
			continue
		}
		alloca, err := state.createEntryAlloca(param.Name, funcType.Params[i])
		if err != nil {
			return nil, err
		}
		llvm.BuildStore(builder, paramValue, alloca)
		state.defineBinding(param.Name, valueBinding{ptr: alloca, typ: funcType.Params[i], mutable: param.Mutable})
		state.bindPackedStoreValue(funcType.Params[i], paramValue)
	}
	if expr.BodyExpr != nil {
		value, actualType, err := state.emitExpr(expr.BodyExpr, funcType.Return)
		if err != nil {
			return nil, err
		}
		if err := state.emitFunctionReturn(value, actualType); err != nil {
			return nil, err
		}
		return fnValue, nil
	}
	if err := state.emitBlock(expr.Body, false); err != nil {
		return nil, err
	}
	if !state.currentBlockTerminated() {
		if err := state.emitActiveScopedCleanup(); err != nil {
			return nil, err
		}
		if state.currentBlockTerminated() {
			return fnValue, nil
		}
		if err := state.emitRegionCleanup(); err != nil {
			return nil, err
		}
		if isVoidType(helperType.Return) {
			llvm.BuildRetVoid(builder)
		} else if retUnion, ok := helperType.Return.(*semantic.ErrorUnionType); ok && isVoidType(retUnion.Value) {
			zeroCode, err := state.errorCodeConstant(0)
			if err != nil {
				return nil, err
			}
			successValue, err := state.wrapVoidErrorUnionCode(retUnion.Errors, zeroCode)
			if err != nil {
				return nil, err
			}
			llvm.BuildRet(builder, successValue)
		} else {
			return nil, fmt.Errorf("lambda helper %s may fall through without returning a value", helperName)
		}
	}
	return fnValue, nil
}

func (s *functionState) emitLambdaExpr(expr *ast.LambdaExpr) (llvm.ValueRef, semantic.Type, error) {
	funcType, ok := s.exprType(expr).(*semantic.FuncType)
	if !ok || funcType == nil {
		return nil, nil, fmt.Errorf("lambda expression is missing a function type")
	}
	captures, err := s.lambdaCaptureBindings(expr)
	if err != nil {
		return nil, nil, err
	}
	helperName := s.g.nextSyntheticHelperName("lambda_")
	if len(captures) == 0 {
		helperValue, err := s.emitLambdaHelper(expr, funcType, nil, nil, helperName)
		if err != nil {
			return nil, nil, err
		}
		return helperValue, funcType, nil
	}
	info, _ := s.g.semanticReadView().LookupLambdas(expr)
	stackBound := info != nil && info.StackBound
	envPtr, envType, err := s.emitLambdaEnvironment(captures, helperName, stackBound)
	if err != nil {
		return nil, nil, err
	}
	helperValue, err := s.emitLambdaHelper(expr, funcType, captures, envType, helperName)
	if err != nil {
		return nil, nil, err
	}
	closureType, err := s.g.ensureLambdaClosureType()
	if err != nil {
		return nil, nil, err
	}
	closurePtr, err := s.allocateLambdaStorage(closureType, helperName+".closure", stackBound)
	if err != nil {
		return nil, nil, err
	}
	codeFieldPtr := llvm.BuildStructGEP2(s.builder, closureType, closurePtr, 0, cStringFree(helperName+".closure.code.ptr"))
	envFieldPtr := llvm.BuildStructGEP2(s.builder, closureType, closurePtr, 1, cStringFree(helperName+".closure.env.ptr"))
	llvm.BuildStore(s.builder, helperValue, codeFieldPtr)
	llvm.BuildStore(s.builder, envPtr, envFieldPtr)
	closureValue, err := s.tagLambdaClosurePointer(closurePtr, helperName+".closure")
	if err != nil {
		return nil, nil, err
	}
	return closureValue, funcType, nil
}

// emitFunctionValueCall calls a function value, which is a plain function or a closure.
// tag gives a built call the attributes of its arguments, the first of which follows
// base hidden ones.
func (s *functionState) emitFunctionValueCall(calleeValue llvm.ValueRef, funcType *semantic.FuncType, callArgs []llvm.ValueRef, callName string, tag func(call llvm.ValueRef, base int)) (llvm.ValueRef, error) {
	if funcType == nil {
		return nil, fmt.Errorf("missing function type for dynamic call")
	}
	layout, err := s.g.computeFuncAbiLayout(funcType)
	if err != nil {
		return nil, err
	}
	hidden := layout.paramBase()
	attribute := func(call llvm.ValueRef, base int) {
		if layout.sret {
			s.addCallSretAttr(call, layout.sretType)
		}
		if tag != nil {
			tag(call, base)
		}
	}
	rawLLVMType, err := s.g.lowerFunctionType(funcType)
	if err != nil {
		return nil, err
	}
	closureLLVMType, err := s.g.lowerFunctionType(s.lambdaClosureFunctionType(funcType))
	if err != nil {
		return nil, err
	}
	closureType, err := s.g.ensureLambdaClosureType()
	if err != nil {
		return nil, err
	}
	usizeType := s.g.namedType("usize")
	llvmSizeType, err := s.g.lowerType(usizeType)
	if err != nil {
		return nil, err
	}
	llvmReturnType, err := s.g.lowerFunctionReturnType(funcType.Return)
	if err != nil {
		return nil, err
	}
	ptrType := llvm.PointerTypeInContext(s.g.context, 0)
	tagMask := llvm.ConstInt(llvmSizeType, 1, 0)
	zero := llvm.ConstInt(llvmSizeType, 0, 0)
	allOnes := llvm.ConstAllOnes(llvmSizeType)
	clearMask := llvm.ConstSub(allOnes, tagMask)

	calleeInt := llvm.BuildPtrToInt(s.builder, calleeValue, llvmSizeType, cStringFree(callName+".callee.int"))
	calleeTag := llvm.BuildAnd(s.builder, calleeInt, tagMask, cStringFree(callName+".callee.tag"))
	isClosure := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), calleeTag, zero, cStringFree(callName+".callee.is_closure"))

	rawBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(callName+".raw"))
	closureBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(callName+".closure"))
	mergeBB := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree(callName+".merge"))
	llvm.BuildCondBr(s.builder, isClosure, closureBB, rawBB)

	incomingValues := make([]llvm.ValueRef, 0, 2)
	incomingBlocks := make([]llvm.BlockRef, 0, 2)
	returnsVoid := isVoidType(funcType.Return) || layout.sret
	rawCallName := callName + ".raw"
	closureCallName := callName + ".closure"
	if returnsVoid {
		rawCallName = ""
		closureCallName = ""
	}

	llvm.PositionBuilderAtEnd(s.builder, rawBB)
	rawCall := s.buildTypedCall(rawLLVMType, calleeValue, callArgs, rawCallName, funcType)
	attribute(rawCall, hidden)
	if !s.currentBlockTerminated() {
		rawEnd := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, mergeBB)
		if !returnsVoid {
			incomingValues = append(incomingValues, rawCall)
			incomingBlocks = append(incomingBlocks, rawEnd)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, closureBB)
	closureInt := llvm.BuildAnd(s.builder, calleeInt, clearMask, cStringFree(callName+".closure.int"))
	closurePtr := llvm.BuildIntToPtr(s.builder, closureInt, ptrType, cStringFree(callName+".closure.ptr"))
	codePtrPtr := llvm.BuildStructGEP2(s.builder, closureType, closurePtr, 0, cStringFree(callName+".closure.code.ptr"))
	envPtrPtr := llvm.BuildStructGEP2(s.builder, closureType, closurePtr, 1, cStringFree(callName+".closure.env.ptr"))
	codePtr := llvm.BuildLoad2(s.builder, ptrType, codePtrPtr, cStringFree(callName+".closure.code"))
	envPtr := llvm.BuildLoad2(s.builder, ptrType, envPtrPtr, cStringFree(callName+".closure.env"))
	closureArgs := make([]llvm.ValueRef, 0, len(callArgs)+1)
	closureArgs = append(closureArgs, callArgs[:hidden]...)
	closureArgs = append(closureArgs, envPtr)
	closureArgs = append(closureArgs, callArgs[hidden:]...)
	closureCall := s.buildTypedCall(closureLLVMType, codePtr, closureArgs, closureCallName, funcType)
	attribute(closureCall, hidden+1)
	if !s.currentBlockTerminated() {
		closureEnd := llvm.GetInsertBlock(s.builder)
		llvm.BuildBr(s.builder, mergeBB)
		if !returnsVoid {
			incomingValues = append(incomingValues, closureCall)
			incomingBlocks = append(incomingBlocks, closureEnd)
		}
	}

	llvm.PositionBuilderAtEnd(s.builder, mergeBB)
	if returnsVoid {
		return nil, nil
	}
	if len(incomingValues) == 1 {
		return incomingValues[0], nil
	}
	phi := llvm.BuildPhi(s.builder, llvmReturnType, cStringFree(callName))
	llvm.AddIncoming(phi, llvmValueSlicePtr(incomingValues), llvmBlockSlicePtr(incomingBlocks), llvm.Unsigned(len(incomingBlocks)))
	return phi, nil
}
