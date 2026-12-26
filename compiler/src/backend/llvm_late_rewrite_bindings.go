//go:build cgo

package backend

// Bindings for late table, zeroed-load and split-half rewrites, and the
// cleanup that propagates facts exposed by late loop rewrites.

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"elisacore/src/backend/llvm"
)

func parseLLVMIRForSplitHalfTest(ir string) (*llvmGenerator, error) {
	context := llvm.ContextCreate()
	if context == nil {
		return nil, fmt.Errorf("failed to create LLVM context for split-half test IR")
	}
	text := llvm.CString(ir)
	name := llvm.CString("split-half-add-test")
	buffer := llvm.CreateMemoryBufferWithMemoryRangeCopy(text, llvm.Size(len(ir)), name)
	llvm.Free(unsafe.Pointer(text))
	llvm.Free(unsafe.Pointer(name))
	if buffer == nil {
		llvm.ContextDispose(context)
		return nil, fmt.Errorf("failed to create LLVM buffer for split-half test IR")
	}
	var module llvm.ModuleRef
	var message *llvm.Char
	// Use the buffer-consuming API for compatibility with LLVM 21, which is
	// still supported by this project. LLVMParseIRInContext consumes buffer on
	// both success and parse failure.
	status := llvm.ParseIRInContext(context, buffer, &module, &message)
	if status != 0 || module == nil {
		detail := "unknown LLVM IR parse error"
		if message != nil {
			detail = llvm.GoString(message)
			llvm.DisposeMessage(message)
		}
		if module != nil {
			llvm.DisposeModule(module)
		}
		llvm.ContextDispose(context)
		return nil, fmt.Errorf("parse split-half test IR: %s", detail)
	}
	if message != nil {
		llvm.DisposeMessage(message)
	}
	return &llvmGenerator{context: context, module: module, requestedTargetTriple: foreignTargetNamedBy(ir)}, nil
}

// foreignTargetNamedBy is the triple that textual IR states when it is one of an architecture
// other than the host's, and "" otherwise. A pass that serves one architecture must see it in its
// tests on every host, while a test that runs its program needs the host's own target.
func foreignTargetNamedBy(ir string) string {
	_, after, found := strings.Cut(ir, "target triple = \"")
	if !found {
		return ""
	}
	triple, _, _ := strings.Cut(after, "\"")
	architecture, _, _ := strings.Cut(triple, "-")
	if architecture == "arm64" {
		architecture = "aarch64"
	}
	host := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	if architecture == host {
		return ""
	}
	return triple
}

// Late loop rewrites expose new branch facts after LLVM's default pipeline.
// Keep policy here so adjusting cleanup does not rebuild the native pass library.
func simplifyLateLoopFacts(g *llvmGenerator) error {
	options := llvm.CreatePassBuilderOptions()
	defer llvm.DisposePassBuilderOptions(options)
	pipeline := cString("function(sccp,instcombine<no-verify-fixpoint>,simplifycfg)")
	defer llvm.Free(unsafe.Pointer(pipeline))
	if failure := llvm.RunPasses(g.module, pipeline, g.targetMachine, options); failure != nil {
		message := llvm.GetErrorMessage(failure)
		return fmt.Errorf("late loop fact cleanup failed: %s", llvm.DisposeLLVMErrorMessage(message, "unknown LLVM pass pipeline error"))
	}
	return nil
}
