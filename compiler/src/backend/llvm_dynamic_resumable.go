//go:build cgo

package backend

import (
	"fmt"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

const resumableProtocolBodyPrefix = "dyn.resume.body."

func protocolHasCallbacks(signature *semantic.FuncType) bool {
	for _, name := range signature.ImplicitParamNames {
		if strings.HasPrefix(name, "$effect$") {
			return true
		}
	}
	return false
}

func (g *llvmGenerator) markProtocolResumable(function llvm.ValueRef) {
	if g.suspendedFunctions == nil {
		g.suspendedFunctions = make(map[llvm.ValueRef]bool)
	}
	g.suspendedFunctions[function] = true
	g.addFunctionStringAttribute(function, "elisa.effect", suspendedFunctionRole)
}

func (g *llvmGenerator) protocolCoroutineEntry(body llvm.ValueRef) llvm.ValueRef {
	name := cStringFree(llvm.ValueName(body) + ".resumable")
	if existing := llvm.GetNamedFunction(g.module, name); existing != nil {
		return existing
	}
	pointer := llvm.PointerTypeInContext(g.context, 0)
	parameters := []llvm.TypeRef{pointer}
	for index := llvm.Unsigned(0); index < llvm.CountParams(body); index++ {
		parameters = append(parameters, llvm.TypeOf(llvm.GetParam(body, index)))
	}
	if llvm.GetTypeKind(llvm.GetReturnType(llvm.GlobalGetValueType(body))) != llvm.VoidTypeKind {
		parameters = append(parameters, pointer)
	}
	entryType := llvm.FunctionType(pointer, llvmTypeSlicePtr(parameters), llvm.Unsigned(len(parameters)), 0)
	entry := llvm.AddFunction(g.module, name, entryType)
	llvm.SetAlignment(entry, 2)
	g.addFunctionStringAttribute(entry, "elisa.resumable.entry", "1")
	return entry
}

// The coroutine variant reads its operation parameters as coroutine entries.
// The ordinary method and its synchronous callback convention stay available.
func (g *llvmGenerator) dynamicCoroutineMethod(symbol *semantic.Symbol, method llvm.ValueRef, actual, slot *semantic.FuncType) (llvm.ValueRef, *semantic.FuncType, error) {
	body := method
	if protocolHasCallbacks(actual) {
		name := resumableProtocolBodyPrefix + llvm.ValueName(method)
		body = llvm.GetNamedFunction(g.module, cStringFree(name))
		if body == nil {
			declaration, ok := symbol.Node.(*ast.FuncDecl)
			if !ok {
				return nil, nil, fmt.Errorf("missing body for resumable protocol method %s", symbol.Name)
			}
			var err error
			body, err = g.addFunction(name, actual)
			if err != nil {
				return nil, nil, err
			}
			llvm.SetLinkage(body, llvm.PrivateLinkage)
			g.markProtocolResumable(body)
			if err := g.defineFunctionBody(declaration, actual, body); err != nil {
				return nil, nil, err
			}
		}
	}
	return g.dynamicEffectAdapter(body, actual, slot, true)
}

func (s *functionState) protocolSuspensionSymbol(argument ast.Expr) *semantic.Symbol {
	ident, ok := argument.(*ast.Ident)
	if !ok {
		return nil
	}
	symbol, ok := s.g.lookupGlobalSymbol(ident.Name, "protocol operation suspension")
	if !ok || symbol == nil {
		return nil
	}
	declaration, _ := symbol.Node.(*ast.FuncDecl)
	role, _ := loweredEffectRole(declaration)
	if role != "suspend" {
		return nil
	}
	return symbol
}

func (s *functionState) coroutineOperation(symbol *semantic.Symbol) (llvm.ValueRef, error) {
	signature, ok := symbol.Type.(*semantic.FuncType)
	if !ok {
		return nil, fmt.Errorf("invalid coroutine operation %s", symbol.Name)
	}
	placeholder, err := s.g.ensureFunctionDeclared(symbol.Name, signature)
	if err != nil {
		return nil, err
	}
	body, _, err := s.g.dynamicEffectAdapter(placeholder, signature, signature, true)
	if err != nil {
		return nil, err
	}
	return s.g.protocolCoroutineEntry(body), nil
}

func (s *functionState) emitIndirectResumableCall(callee llvm.ValueRef, signature *semantic.FuncType, args, regionArenaArgs []llvm.ValueRef) (llvm.ValueRef, semantic.Type, error) {
	if !s.currentFunctionSuspends() {
		return nil, nil, fmt.Errorf("resumable protocol call is outside a coroutine")
	}
	previous := s.resumableCallTarget
	s.resumableCallTarget = callee
	defer func() { s.resumableCallTarget = previous }()
	return s.emitResolvedCall(callee, signature, true, args, regionArenaArgs)
}

// A suspending operation uses its aligned coroutine entry. A synchronous
// operation uses a tagged pointer to its existing function value, which can
// itself be a capturing closure. The box stays in the caller's coroutine frame.
func (s *functionState) emitProtocolCallbackArgument(arg ast.Expr, expected semantic.Type, signature *semantic.FuncType, index int, resumable bool, suspension *semantic.Symbol) (llvm.ValueRef, error) {
	if suspension != nil {
		return s.coroutineOperation(suspension)
	}
	value, _, err := s.emitCallArg(arg, expected, signature, index)
	if err != nil || !resumable {
		return value, err
	}
	implicitIndex := index - backendExplicitParamCount(signature, nil)
	if implicitIndex < 0 || implicitIndex >= len(signature.ImplicitParamNames) ||
		!strings.HasPrefix(signature.ImplicitParamNames[implicitIndex], "$effect$") {
		return value, nil
	}
	box, err := s.createEntryAlloca("dyn.callback.box", expected)
	if err != nil {
		return nil, err
	}
	llvm.BuildStore(s.builder, value, box)
	word, err := s.g.lowerType(s.g.namedType("usize"))
	if err != nil {
		return nil, err
	}
	address := llvm.BuildPtrToInt(s.builder, box, word, cStringFree("dyn.callback.address"))
	tag := llvm.BuildOr(s.builder, address, llvm.ConstInt(word, 1, 0), cStringFree("dyn.callback.tag"))
	return llvm.BuildIntToPtr(s.builder, tag, llvm.TypeOf(box), cStringFree("dyn.callback.sync")), nil
}

func (s *functionState) emitProtocolCoroutineOperation(callee llvm.ValueRef, signature *semantic.FuncType, args, regions []llvm.ValueRef) (llvm.ValueRef, semantic.Type, error) {
	word, err := s.g.lowerType(s.g.namedType("usize"))
	if err != nil {
		return nil, nil, err
	}
	address := llvm.BuildPtrToInt(s.builder, callee, word, cStringFree("dyn.operation.address"))
	one := llvm.ConstInt(word, 1, 0)
	tag := llvm.BuildAnd(s.builder, address, one, cStringFree("dyn.operation.tag"))
	synchronous := llvm.BuildICmp(s.builder, llvm.IntPredicate(llvm.IntNE), tag, llvm.ConstInt(word, 0, 0), cStringFree("dyn.operation.is_sync"))
	syncBlock := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("dyn.operation.sync"))
	suspendBlock := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("dyn.operation.suspend"))
	join := llvm.AppendBasicBlockInContext(s.g.context, s.fnValue, cStringFree("dyn.operation.join"))
	llvm.BuildCondBr(s.builder, synchronous, syncBlock, suspendBlock)

	llvm.PositionBuilderAtEnd(s.builder, syncBlock)
	clear := llvm.ConstSub(llvm.ConstAllOnes(word), one)
	boxAddress := llvm.BuildAnd(s.builder, address, clear, cStringFree("dyn.operation.box.address"))
	pointer := llvm.PointerTypeInContext(s.g.context, 0)
	box := llvm.BuildIntToPtr(s.builder, boxAddress, pointer, cStringFree("dyn.operation.box"))
	callback := llvm.BuildLoad2(s.builder, pointer, box, cStringFree("dyn.operation.callback"))
	syncResult, resultType, err := s.emitResolvedCall(callback, signature, false, args, regions)
	if err != nil {
		return nil, nil, err
	}
	syncEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, join)

	llvm.PositionBuilderAtEnd(s.builder, suspendBlock)
	resumed, _, err := s.emitIndirectResumableCall(callee, signature, args, regions)
	if err != nil {
		return nil, nil, err
	}
	suspendEnd := llvm.GetInsertBlock(s.builder)
	llvm.BuildBr(s.builder, join)

	llvm.PositionBuilderAtEnd(s.builder, join)
	if isVoidType(resultType) {
		return nil, resultType, nil
	}
	result := llvm.BuildPhi(s.builder, llvm.TypeOf(syncResult), cStringFree("dyn.operation.result"))
	values := []llvm.ValueRef{syncResult, resumed}
	blocks := []llvm.BlockRef{syncEnd, suspendEnd}
	llvm.AddIncoming(result, &values[0], &blocks[0], llvm.Unsigned(len(values)))
	return result, resultType, nil
}
