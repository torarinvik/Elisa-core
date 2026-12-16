//go:build cgo

package backend

import (
	"unsafe"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

// externValuePrefix starts the symbol of every forwarding function. Stage1 uses the
// same names, so objects of both compilers share one forwarder per C function.
const externValuePrefix = "__elisa_extern_value."

// noteNativeExtern remembers the functions whose code, and so whose alignment, may
// come from a C compiler.
func (g *llvmGenerator) noteNativeExtern(value llvm.ValueRef, fn *semantic.FuncType) {
	if fn == nil || !fn.IsNativeExtern {
		return
	}
	if g.nativeExterns == nil {
		g.nativeExterns = map[llvm.ValueRef]bool{}
	}
	g.nativeExterns[value] = true
}

// forwardExternFunctionValues replaces the address of an `extern` function by that of
// a forwarding function wherever the program uses it as a value. The low bit of a
// function value marks a closure, and a C compiler may start an x86 function at an odd
// address; the forwarder is defined here and starts at an even one. Direct calls still
// call the C function itself. Other targets align their instructions to at least two
// bytes and are left alone.
func (g *llvmGenerator) forwardExternFunctionValues(targetTriple string) {
	if !targetIsX86(targetTriple) {
		return
	}
	for fn := llvm.GetFirstFunction(g.module); fn != nil; fn = llvm.GetNextFunction(fn) {
		if !g.nativeExterns[fn] || llvm.CountBasicBlocks(fn) != 0 || llvm.IsIntrinsic(fn) {
			continue
		}
		switch llvm.GetFunctionCallConv(fn) {
		case llvm.FastCallConv, llvm.ColdCallConv:
			// Conventions of LLVM's own that no C function has.
			continue
		}
		directCalls, usedAsValue := functionUses(fn)
		if !usedAsValue {
			continue
		}
		forwarder := g.externForwarder(fn)
		llvm.ReplaceAllUsesWith(fn, forwarder)
		for _, call := range directCalls {
			llvm.SetCalledValue(call, fn)
		}
		// A partition that gains specializations after its first pass already has one.
		if llvm.CountBasicBlocks(forwarder) == 0 {
			g.emitExternForwarderBody(forwarder, fn)
		}
	}
}

// functionUses returns the calls whose callee is fn, and whether anything else uses
// its address.
func functionUses(fn llvm.ValueRef) (directCalls []llvm.ValueRef, usedAsValue bool) {
	for use := llvm.GetFirstUse(fn); use != nil; use = llvm.GetNextUse(use) {
		user := llvm.GetUser(use)
		if !llvm.IsCall(user) || llvm.CalledValue(user) != fn {
			usedAsValue = true
			continue
		}
		directCalls = append(directCalls, user)
		usedAsValue = usedAsValue || llvm.CallPassesArgument(user, fn)
	}
	return directCalls, usedAsValue
}

// externForwarder returns the forwarder of fn, declaring it on first use. Like a program region, it is
// linkonce: separately compiled objects and partitions agree on its address, so two
// values of one C function compare equal across them.
func (g *llvmGenerator) externForwarder(fn llvm.ValueRef) llvm.ValueRef {
	nameC := llvm.CString(externValuePrefix + llvm.ValueName(fn))
	defer llvm.Free(unsafe.Pointer(nameC))
	if existing := llvm.GetNamedFunction(g.module, nameC); existing != nil {
		return existing
	}
	fnType := llvm.FunctionType(llvm.VoidTypeInContext(g.context), nil, 0, 1)
	forwarder := llvm.AddFunction(g.module, nameC, fnType)
	llvm.SetLinkage(forwarder, llvm.LinkOnceAnyLinkage)
	llvm.SetFunctionCallConv(forwarder, llvm.GetFunctionCallConv(fn))
	// Callers use the C function's type, not the forwarder's own.
	g.addFunctionStringAttribute(forwarder, "thunk", "")
	return forwarder
}

// emitExternForwarderBody makes forwarder a jump to fn. A variadic function that
// musttail-calls another passes on every argument register and the stack untouched,
// and the C function returns to the original caller. So one forwarder serves any
// signature, struct and variadic arguments included, even when two externs declare
// one C function with different types.
func (g *llvmGenerator) emitExternForwarderBody(forwarder, fn llvm.ValueRef) {
	builder := llvm.CreateBuilderInContext(g.context)
	defer llvm.DisposeBuilder(builder)
	entry := llvm.AppendBasicBlockInContext(g.context, forwarder, cStringFree("entry"))
	llvm.PositionBuilderAtEnd(builder, entry)
	noName := llvm.CString("")
	defer llvm.Free(unsafe.Pointer(noName))
	call := llvm.BuildCall2(builder, llvm.GlobalGetValueType(forwarder), fn, nil, 0, noName)
	llvm.SetInstructionCallConv(call, llvm.GetFunctionCallConv(fn))
	llvm.SetMustTailCall(call)
	llvm.BuildRetVoid(builder)
}
