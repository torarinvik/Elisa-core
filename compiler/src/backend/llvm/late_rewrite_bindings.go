//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/Core.h>
#include <llvm-c/IRReader.h>
#include <llvm-c/TargetMachine.h>
#include <llvm-c/Transforms/PassBuilder.h>
unsigned elisacoreCanonicalizeSplitHalfUnsignedAdds(LLVMModuleRef Module);
unsigned elisacoreForwardZeroedLoads(LLVMModuleRef Module);
unsigned elisacoreInferConstantTableRanges(LLVMModuleRef Module);
int elisacoreTableUnrollSupported(void);
int elisacoreUnrollConstantTableLoops(LLVMModuleRef Module, LLVMTargetMachineRef Target);
*/
import "C"

func TableUnrollSupported() bool { return C.elisacoreTableUnrollSupported() != 0 }

func UnrollConstantTableLoops(module ModuleRef, target TargetMachineRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreUnrollConstantTableLoops(module, target))
}

func InferConstantTableRanges(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreInferConstantTableRanges(module))
}

func ForwardZeroedLoads(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreForwardZeroedLoads(module))
}

func CanonicalizeSplitHalfUnsignedAdds(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreCanonicalizeSplitHalfUnsignedAdds(module))
}

// CreateMemoryBufferWithMemoryRangeCopy calls LLVMCreateMemoryBufferWithMemoryRangeCopy.
func CreateMemoryBufferWithMemoryRangeCopy(inputData *Char, inputDataLength Size, bufferName *Char) MemoryBufferRef {
	return C.LLVMCreateMemoryBufferWithMemoryRangeCopy(inputData, inputDataLength, bufferName)
}

// ParseIRInContext calls LLVMParseIRInContext.
func ParseIRInContext(context ContextRef, memoryBuffer MemoryBufferRef, outModule *ModuleRef, outMessage **Char) Bool {
	return C.LLVMParseIRInContext(context, memoryBuffer, outModule, outMessage)
}

// CreatePassBuilderOptions calls LLVMCreatePassBuilderOptions.
func CreatePassBuilderOptions() PassBuilderOptionsRef {
	return C.LLVMCreatePassBuilderOptions()
}

// DisposePassBuilderOptions calls LLVMDisposePassBuilderOptions.
func DisposePassBuilderOptions(passBuilderOptions PassBuilderOptionsRef) {
	C.LLVMDisposePassBuilderOptions(passBuilderOptions)
}

// RunPasses calls LLVMRunPasses.
func RunPasses(module ModuleRef, char *Char, targetMachine TargetMachineRef, passBuilderOptions PassBuilderOptionsRef) ErrorRef {
	return C.LLVMRunPasses(module, char, targetMachine, passBuilderOptions)
}

// GetErrorMessage calls LLVMGetErrorMessage.
func GetErrorMessage(err ErrorRef) *Char {
	return C.LLVMGetErrorMessage(err)
}
