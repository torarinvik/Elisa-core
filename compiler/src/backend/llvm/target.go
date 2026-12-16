//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <llvm-c/BitWriter.h>
#include <llvm-c/Core.h>
unsigned elisacoreFoldInterleavedByteStores(LLVMModuleRef);
unsigned elisacoreFoldSplitSignedGuards(LLVMModuleRef);
void elisacoreFoldWideVectorOrAccumulators(LLVMModuleRef);
#include <llvm-c/Error.h>
#include <llvm-c/Target.h>
#include <llvm-c/TargetMachine.h>
#include <llvm-c/Transforms/PassBuilder.h>
#include "parallel_emit.h"
#include <string.h>

static LLVMBool elisacoreInitializeNativeTarget(void) {
	return LLVMInitializeNativeTarget();
}

// The asm parser is needed by inline asm (trap exit edges), including in
// modules restored from the optimized-module cache.
static LLVMBool elisacoreInitializeNativeAsmPrinter(void) {
	return LLVMInitializeNativeAsmPrinter() || LLVMInitializeNativeAsmParser();
}

static void elisacoreInitializeAllTargetsForCrossEmission(void) {
	LLVMInitializeAllTargetInfos();
	LLVMInitializeAllTargets();
	LLVMInitializeAllTargetMCs();
	LLVMInitializeAllAsmPrinters();
	LLVMInitializeAllAsmParsers();
}

unsigned elisacoreRemoveIndexedPrefixFills(LLVMModuleRef);

static char *elisacoreRunOptimizationPipeline(
	LLVMModuleRef Module,
	LLVMTargetMachineRef TargetMachine,
	char *PassPipeline,
	char *AAPipeline,
	int InlinerThreshold,
	int DebugLogging) {
	LLVMPassBuilderOptionsRef Options = LLVMCreatePassBuilderOptions();
	if (Options == NULL) {
		return LLVMGetErrorMessage(LLVMCreateStringError("failed to create LLVM pass builder options"));
	}
	LLVMPassBuilderOptionsSetDebugLogging(Options, DebugLogging);
	LLVMPassBuilderOptionsSetLoopInterleaving(Options, 1);
	LLVMPassBuilderOptionsSetLoopVectorization(Options, 1);
	LLVMPassBuilderOptionsSetSLPVectorization(Options, 1);
	LLVMPassBuilderOptionsSetLoopUnrolling(Options, 1);
	elisacoreSetAliasAnalyses(Options, Module, TargetMachine, AAPipeline);
	if (InlinerThreshold > 0) LLVMPassBuilderOptionsSetInlinerThreshold(Options, InlinerThreshold);
	const char *prefix = "function(mem2reg,div-rem-pairs),";
	LLVMErrorRef Err = NULL;
	if (strncmp(PassPipeline, prefix, strlen(prefix)) == 0 &&
	    strstr(PassPipeline, "default<O3>") != NULL) {
		Err = elisacoreRunEarlyDivisionPipeline(Module, TargetMachine, Options);
		if (Err == NULL) elisacoreAggregateCopiesToMemcpy(Module);
		if (Err == NULL) elisacoreFoldMaskedSplitMultiplies(Module);
		if (Err == NULL) elisacoreElideArrayRoundTrips(Module);
		if (Err == NULL) elisacoreElideScratchPrefixInitializers(Module);
		// Prove fills dead before unrolling splits countdown scans.
		if (Err == NULL) elisacoreRemoveIndexedPrefixFills(Module);
		if (Err == NULL) Err = LLVMRunPasses(Module, PassPipeline + strlen(prefix), TargetMachine, Options);
	} else {
		Err = LLVMRunPasses(Module, PassPipeline, TargetMachine, Options);
	}
	LLVMDisposePassBuilderOptions(Options);
	if (Err == NULL) {
		return NULL;
	}
	return LLVMGetErrorMessage(Err);
}

unsigned elisacorePeelSmallValidationLoops(LLVMModuleRef Module);
unsigned elisacoreUnrollGuardedReductions(LLVMModuleRef Module);
unsigned elisacoreCsscAbsoluteRangeChecks(LLVMModuleRef Module, LLVMTargetMachineRef Target);
unsigned elisacoreShouldRevisitNestedVectors(LLVMModuleRef Module);
unsigned elisacoreOptimizeOrderedConversions(LLVMModuleRef Module, LLVMTargetMachineRef Target);
unsigned elisacoreElideArrayRoundTrips(LLVMModuleRef Module);
unsigned elisacoreAggregateCopiesToMemcpy(LLVMModuleRef Module);
unsigned elisacoreInlineSmallRecursiveFunctions(LLVMModuleRef Module, LLVMTargetMachineRef Target);
unsigned elisacoreInlineRelatedAggregateCalls(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreExpandBoundedCopies(LLVMModuleRef);
unsigned elisacoreConnectTrapExits(LLVMModuleRef);
unsigned elisacoreOrderBitTestOperands(LLVMModuleRef);
unsigned elisacoreAnnotateArrayValueRanges(LLVMModuleRef);
unsigned elisacoreRemoveDeadTrapExits(LLVMModuleRef);
unsigned elisacoreRemoveIndexedPrefixFills(LLVMModuleRef);
unsigned elisacoreRemoveProvenChecks(LLVMModuleRef);
unsigned elisacoreFoldRecursiveArgumentBounds(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreUnrollNestedScans(LLVMModuleRef Module);
unsigned elisacoreInlineSmallRecursion(LLVMModuleRef Module);
unsigned elisacorePredicatePrivateBitUpdates(LLVMModuleRef Module);
unsigned elisacoreSinkPrivateInitializations(LLVMModuleRef Module);
unsigned elisacoreElideFullArrayInitializers(LLVMModuleRef Module);


// Stamp "target-cpu"/"target-features" on every defined function that lacks them, the
// way clang's frontend does. A non-LTO object gets its CPU from the TargetMachine that
// emits it; LTO bitcode is code-generated later by the LINKER, which only sees what the
// bitcode carries, so without these attributes `-flto` would silently drop the host
// tuning (`-mcpu=native`) that the in-process object path applies.
static void elisacoreStampTargetAttributes(LLVMModuleRef M, LLVMTargetMachineRef TM) {
	char *cpu = LLVMGetTargetMachineCPU(TM);
	char *features = LLVMGetTargetMachineFeatureString(TM);
	LLVMContextRef ctx = LLVMGetModuleContext(M);
	for (LLVMValueRef fn = LLVMGetFirstFunction(M); fn != NULL; fn = LLVMGetNextFunction(fn)) {
		if (LLVMIsDeclaration(fn)) {
			continue;
		}
		if (cpu != NULL && cpu[0] != '\0' &&
			LLVMGetStringAttributeAtIndex(fn, LLVMAttributeFunctionIndex, "target-cpu", 10) == NULL) {
			LLVMAttributeRef a = LLVMCreateStringAttribute(ctx, "target-cpu", 10, cpu, (unsigned)strlen(cpu));
			LLVMAddAttributeAtIndex(fn, LLVMAttributeFunctionIndex, a);
		}
		if (features != NULL && features[0] != '\0' &&
			LLVMGetStringAttributeAtIndex(fn, LLVMAttributeFunctionIndex, "target-features", 15) == NULL) {
			LLVMAttributeRef a = LLVMCreateStringAttribute(ctx, "target-features", 15, features, (unsigned)strlen(features));
			LLVMAddAttributeAtIndex(fn, LLVMAttributeFunctionIndex, a);
		}
	}
	LLVMDisposeMessage(cpu);
	LLVMDisposeMessage(features);
}

*/
import "C"

import (
	"fmt"
	"sync"
)

var targetInitOnce sync.Once

var targetInitErr error

// DiscardLLVMValueNames applies the object-emission policy before lowering so
// the exact bitcode bytes used by optimized-module cache lookups are stable
// across WriteObject and other callers.
func DiscardLLVMValueNames(context ContextRef) {
	if context != nil {
		C.LLVMContextSetDiscardValueNames(context, 1)
	}
}

func EnsureLLVMTargetRegistry() error {
	targetInitOnce.Do(func() {
		if C.elisacoreInitializeNativeTarget() != 0 {
			targetInitErr = fmt.Errorf("failed to initialize native LLVM target")
			return
		}
		if C.elisacoreInitializeNativeAsmPrinter() != 0 {
			targetInitErr = fmt.Errorf("failed to initialize native LLVM asm printer")
			return
		}
		C.elisacoreInitializeAllTargetsForCrossEmission()
		C.elisacoreConfigureSelectiveScheduler()
		C.elisacoreConfigureBoundedUnroll()
	})
	return targetInitErr
}

// EnsureO3UnrollThreshold calls elisacoreEnsureO3UnrollThreshold.
func EnsureO3UnrollThreshold(int Int) {
	C.elisacoreEnsureO3UnrollThreshold(int)
}

// WriteBitcodeToFile calls LLVMWriteBitcodeToFile.
func WriteBitcodeToFile(module ModuleRef, path *Char) Int {
	return C.LLVMWriteBitcodeToFile(module, path)
}

// TargetMachineEmitToFile calls LLVMTargetMachineEmitToFile.
func TargetMachineEmitToFile(target TargetMachineRef, module ModuleRef, filename *Char, codegen CodeGenFileType, errorMessage **Char) Bool {
	return C.LLVMTargetMachineEmitToFile(target, module, filename, codegen, errorMessage)
}

// ObjectFile is C's LLVMObjectFile.
const ObjectFile = C.LLVMObjectFile

// RunOptimizationPipeline calls elisacoreRunOptimizationPipeline.
func RunOptimizationPipeline(module ModuleRef, targetMachine TargetMachineRef, passPipeline *Char, aaPipeline *Char, inlinerThreshold Int, debugLogging Int) *Char {
	return C.elisacoreRunOptimizationPipeline(module, targetMachine, passPipeline, aaPipeline, inlinerThreshold, debugLogging)
}

// ScanCleanup is C's ELISACORE_SCAN_CLEANUP.
const ScanCleanup = C.ELISACORE_SCAN_CLEANUP

// ElideArrayRoundTrips calls elisacoreElideArrayRoundTrips.
func ElideArrayRoundTrips(module ModuleRef) Unsigned {
	return C.elisacoreElideArrayRoundTrips(module)
}

// RemoveIndexedPrefixFills calls elisacoreRemoveIndexedPrefixFills.
func RemoveIndexedPrefixFills(module ModuleRef) Unsigned {
	return C.elisacoreRemoveIndexedPrefixFills(module)
}

// ElideFullArrayInitializers calls elisacoreElideFullArrayInitializers.
func ElideFullArrayInitializers(module ModuleRef) Unsigned {
	return C.elisacoreElideFullArrayInitializers(module)
}

// ShouldRevisitNestedVectors calls elisacoreShouldRevisitNestedVectors.
func ShouldRevisitNestedVectors(module ModuleRef) Unsigned {
	return C.elisacoreShouldRevisitNestedVectors(module)
}

// OptimizeOrderedConversions calls elisacoreOptimizeOrderedConversions.
func OptimizeOrderedConversions(module ModuleRef, target TargetMachineRef) Unsigned {
	return C.elisacoreOptimizeOrderedConversions(module, target)
}

// AnnotateArrayValueRanges calls elisacoreAnnotateArrayValueRanges.
func AnnotateArrayValueRanges(module ModuleRef) Unsigned {
	return C.elisacoreAnnotateArrayValueRanges(module)
}

// RemoveDeadTrapExits calls elisacoreRemoveDeadTrapExits.
func RemoveDeadTrapExits(module ModuleRef) Unsigned {
	return C.elisacoreRemoveDeadTrapExits(module)
}

// RemoveProvenChecks calls elisacoreRemoveProvenChecks.
func RemoveProvenChecks(module ModuleRef) Unsigned {
	return C.elisacoreRemoveProvenChecks(module)
}

// SpecializeValidationEpilogues calls elisacoreSpecializeValidationEpilogues.
func SpecializeValidationEpilogues(module ModuleRef) Unsigned {
	return C.elisacoreSpecializeValidationEpilogues(module)
}

// CompactEvenRanges calls elisacoreCompactEvenRanges.
func CompactEvenRanges(module ModuleRef) Unsigned {
	return C.elisacoreCompactEvenRanges(module)
}

// CsscAbsoluteRangeChecks calls elisacoreCsscAbsoluteRangeChecks.
func CsscAbsoluteRangeChecks(module ModuleRef, target TargetMachineRef) Unsigned {
	return C.elisacoreCsscAbsoluteRangeChecks(module, target)
}

// FoldRecursiveArgumentBounds calls elisacoreFoldRecursiveArgumentBounds.
func FoldRecursiveArgumentBounds(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreFoldRecursiveArgumentBounds(module, targetMachine)
}

// InlineSmallRecursiveFunctions calls elisacoreInlineSmallRecursiveFunctions.
func InlineSmallRecursiveFunctions(module ModuleRef, target TargetMachineRef) Unsigned {
	return C.elisacoreInlineSmallRecursiveFunctions(module, target)
}

// UnrollGuardedReductions calls elisacoreUnrollGuardedReductions.
func UnrollGuardedReductions(module ModuleRef) Unsigned {
	return C.elisacoreUnrollGuardedReductions(module)
}

// FoldInterleavedByteStores calls elisacoreFoldInterleavedByteStores.
func FoldInterleavedByteStores(module ModuleRef) Unsigned {
	return C.elisacoreFoldInterleavedByteStores(module)
}

// FoldSplitSignedGuards calls elisacoreFoldSplitSignedGuards.
func FoldSplitSignedGuards(module ModuleRef) Unsigned {
	return C.elisacoreFoldSplitSignedGuards(module)
}

// FoldWideVectorOrAccumulators calls elisacoreFoldWideVectorOrAccumulators.
func FoldWideVectorOrAccumulators(module ModuleRef) {
	C.elisacoreFoldWideVectorOrAccumulators(module)
}

// InlineRelatedAggregateCalls calls elisacoreInlineRelatedAggregateCalls.
func InlineRelatedAggregateCalls(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreInlineRelatedAggregateCalls(module, targetMachine)
}

// ExpandBoundedCopies calls elisacoreExpandBoundedCopies.
func ExpandBoundedCopies(module ModuleRef) Unsigned {
	return C.elisacoreExpandBoundedCopies(module)
}

// ConnectTrapExits calls elisacoreConnectTrapExits.
func ConnectTrapExits(module ModuleRef) Unsigned {
	return C.elisacoreConnectTrapExits(module)
}

// OrderBitTestOperands calls elisacoreOrderBitTestOperands.
func OrderBitTestOperands(module ModuleRef) Unsigned {
	return C.elisacoreOrderBitTestOperands(module)
}

// StampTargetAttributes calls elisacoreStampTargetAttributes.
func StampTargetAttributes(module ModuleRef, targetMachine TargetMachineRef) {
	C.elisacoreStampTargetAttributes(module, targetMachine)
}
