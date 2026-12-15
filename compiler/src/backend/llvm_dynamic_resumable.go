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
	g.addFunctionStringAttribute(entry, "elisa.resumable.entry", "1")
	return entry
}

// The coroutine variant reads its operation parameters as coroutine entries.
// The ordinary method and its synchronous callback convention stay available.
func (g *llvmGenerator) dynamicCoroutineMethod(symbol *semantic.Symbol, method llvm.ValueRef, actual, slot *semantic.FuncType) (llvm.ValueRef, error) {
	body := method
	if protocolHasCallbacks(actual) {
		name := resumableProtocolBodyPrefix + llvm.ValueName(method)
		body = llvm.GetNamedFunction(g.module, cStringFree(name))
		if body == nil {
			declaration, ok := symbol.Node.(*ast.FuncDecl)
			if !ok {
				return nil, fmt.Errorf("missing body for resumable protocol method %s", symbol.Name)
			}
			var err error
			body, err = g.addFunction(name, actual)
			if err != nil {
				return nil, err
			}
			llvm.SetLinkage(body, llvm.PrivateLinkage)
			g.markProtocolResumable(body)
			if err := g.defineFunctionBody(declaration, actual, body); err != nil {
				return nil, err
			}
		}
	}
	adapter, _, err := g.dynamicEffectAdapter(body, actual, slot, true)
	if err != nil {
		return nil, err
	}
	return g.protocolCoroutineEntry(adapter), nil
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
