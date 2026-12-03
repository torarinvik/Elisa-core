//go:build cgo

package backend

import (
	"unsafe"

	"elisacore/src/backend/llvm"
)

// panicReportMemoryEffects is LLVM's MemoryEffects encoding (2 bits per location: ArgMem=0,
// InaccessibleMem=1, ErrnoMem=2, Other=3; Ref=1, Mod=2) for
// `memory(argmem: read, inaccessiblemem: readwrite)`. TestPanicReportHelperIsOutlinedAndCold
// checks the printed attribute so an LLVM encoding change cannot slip through.
const panicReportMemoryEffects = 1 | (3 << 2)

const panicReportFunctionName = "elisa.panic.report"

// ensurePanicReportFunction returns the module's single outlined panic reporter:
//
//	void elisa.panic.report(ptr file, int line, int col, ptr message)  ; prints, backtraces, aborts
//
// Outlining keeps every panic site to one cold call, so the code size of a function with a
// `panic(...)` arm no longer blocks inlining. The helper is `noreturn cold noinline nounwind` and
// `memory(argmem: read, inaccessiblemem: readwrite)`: it reads only the strings it is passed, its
// printf/backtrace state is libc-internal, and it never returns, so no caller memory it might
// touch is ever observed again. That lets FunctionAttrs infer `memory(read)` for a function whose
// only write is its panic arm (e.g. a lookup that panics on a miss), so callers keep loaded
// darray headers in registers across the call.
func (s *functionState) ensurePanicReportFunction() (llvm.ValueRef, llvm.TypeRef, error) {
	g := s.g
	ptrType := llvm.PointerTypeInContext(g.context, 0)
	intLLVMType, err := g.lowerType(g.namedType("int"))
	if err != nil {
		return nil, nil, err
	}
	params := []llvm.TypeRef{ptrType, intLLVMType, intLLVMType, ptrType}
	fnType := llvm.FunctionType(llvm.VoidTypeInContext(g.context), (*llvm.TypeRef)(unsafe.Pointer(&params[0])), llvm.Unsigned(len(params)), 0)
	if g.panicReportFn != nil {
		return g.panicReportFn, fnType, nil
	}
	nameC := cString(panicReportFunctionName)
	defer llvm.Free(unsafe.Pointer(nameC))
	fn := llvm.AddFunction(g.module, nameC, fnType)
	llvm.SetLinkage(fn, llvm.PrivateLinkage)
	for _, attr := range []string{"noreturn", "cold", "noinline", "nounwind"} {
		attrC := cString(attr)
		llvm.PanicReportAddEnumAttr(g.context, fn, attrC, 0)
		llvm.Free(unsafe.Pointer(attrC))
	}
	memC := cString("memory")
	llvm.PanicReportAddEnumAttr(g.context, fn, memC, llvm.Uint64(panicReportMemoryEffects))
	llvm.Free(unsafe.Pointer(memC))
	g.panicReportFn = fn

	// Build the body with this function's builder, then restore the insertion point.
	savedBlock := llvm.GetInsertBlock(s.builder)
	entryName := cString("entry")
	entry := llvm.AppendBasicBlockInContext(g.context, fn, entryName)
	llvm.Free(unsafe.Pointer(entryName))
	llvm.PositionBuilderAtEnd(s.builder, entry)
	defer llvm.PositionBuilderAtEnd(s.builder, savedBlock)

	fileParam := llvm.GetParam(fn, 0)
	lineParam := llvm.GetParam(fn, 1)
	colParam := llvm.GetParam(fn, 2)
	messageParam := llvm.GetParam(fn, 3)

	printfFn, printfType, err := s.ensurePrintfFunction()
	if err != nil {
		return nil, nil, err
	}
	printfLLVMType, err := g.lowerFunctionType(printfType)
	if err != nil {
		return nil, nil, err
	}
	formatPtr := s.emitGlobalCStringLiteral("panic at %s:%d:%d: %s\n", "panic.format")
	s.buildCall(printfLLVMType, printfFn, []llvm.ValueRef{formatPtr, fileParam, lineParam, colParam, messageParam}, "")

	backtraceFn, backtraceType, err := s.ensureBacktraceFunction()
	if err != nil {
		return nil, nil, err
	}
	backtraceLLVMType, err := g.lowerFunctionType(backtraceType)
	if err != nil {
		return nil, nil, err
	}
	bufferType := llvm.ArrayType2(ptrType, 64)
	buffer := llvm.BuildAlloca(s.builder, bufferType, cStringFree("panic.backtrace.buffer"))
	frameLimit := llvm.ConstInt(intLLVMType, 64, 0)
	frameCount := s.buildCall(backtraceLLVMType, backtraceFn, []llvm.ValueRef{buffer, frameLimit}, "panic.backtrace.count")
	backtraceHeader := s.emitGlobalCStringLiteral("backtrace:\n", "panic.backtrace.header")
	s.buildCall(printfLLVMType, printfFn, []llvm.ValueRef{backtraceHeader}, "")
	backtraceSymbolsFn, backtraceSymbolsType, err := s.ensureBacktraceSymbolsFDFunction()
	if err != nil {
		return nil, nil, err
	}
	backtraceSymbolsLLVMType, err := g.lowerFunctionType(backtraceSymbolsType)
	if err != nil {
		return nil, nil, err
	}
	stderrFD := llvm.ConstInt(intLLVMType, 2, 0)
	s.buildCall(backtraceSymbolsLLVMType, backtraceSymbolsFn, []llvm.ValueRef{buffer, frameCount, stderrFD}, "")
	abortFn, abortType, err := s.ensureAbortFunction()
	if err != nil {
		return nil, nil, err
	}
	abortLLVMType, err := g.lowerFunctionType(abortType)
	if err != nil {
		return nil, nil, err
	}
	s.buildCall(abortLLVMType, abortFn, nil, "")
	llvm.BuildUnreachable(s.builder)
	return fn, fnType, nil
}
