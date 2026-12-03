//go:build cgo

package llvm

/*
#include <string.h>
#include <llvm-c/Core.h>
#include <llvm-c/TargetMachine.h>

unsigned elisacoreSpecializeShortTrips(LLVMModuleRef, LLVMTargetMachineRef);
int elisacoreBoundedDivisionUnrollSupported(void);
unsigned elisacoreOptimizeBoundedDivisionLoops(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreUnrollLaggedRecurrences(LLVMModuleRef);
unsigned elisacoreBoundedLoopUnswitch(LLVMModuleRef);
unsigned elisacoreGroupRemainderReductions(LLVMModuleRef ModuleRef);
unsigned elisacorePeelRemainderTail(LLVMModuleRef);
unsigned elisacorePackPrivateBoolArrays(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreFoldLittleEndianBytePacks(LLVMModuleRef ModuleRef);
unsigned elisacoreFastCheckedMul(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreProveSqrtNonNaN(LLVMModuleRef);
unsigned elisacoreOptimizeSqrtNonNaN(LLVMModuleRef, LLVMTargetMachineRef);
unsigned elisacoreBiasValidationReturns(LLVMModuleRef);

// Attaches !prof branch_weights {likely, unlikely} to a conditional branch.
static void elisacoreSetLikelyBranchWeights(LLVMContextRef ctx, LLVMValueRef br, unsigned likely, unsigned unlikely) {
	LLVMTypeRef i32 = LLVMInt32TypeInContext(ctx);
	LLVMMetadataRef ops[3];
	ops[0] = LLVMMDStringInContext2(ctx, "branch_weights", strlen("branch_weights"));
	ops[1] = LLVMValueAsMetadata(LLVMConstInt(i32, likely, 0));
	ops[2] = LLVMValueAsMetadata(LLVMConstInt(i32, unlikely, 0));
	LLVMMetadataRef node = LLVMMDNodeInContext2(ctx, ops, 3);
	unsigned kind = LLVMGetMDKindIDInContext(ctx, "prof", strlen("prof"));
	LLVMSetMetadata(br, kind, LLVMMetadataAsValue(ctx, node));
}

unsigned elisacoreValidatedIndexBounds(LLVMModuleRef);
unsigned elisacoreOptimizeIndexBounds(LLVMModuleRef, LLVMTargetMachineRef);
*/
import "C"

func BoundedDivisionUnrollSupported() bool {
	return C.elisacoreBoundedDivisionUnrollSupported() != 0
}

func GroupRemainderReductions(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreGroupRemainderReductions(module))
}

func PeelRemainderTail(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacorePeelRemainderTail(module))
}

func FoldLittleEndianBytePacks(module ModuleRef) int {
	if module == nil {
		return 0
	}
	return int(C.elisacoreFoldLittleEndianBytePacks(module))
}

func SetLikelyBranchWeights(context ContextRef, branch ValueRef, likely, unlikely Unsigned) {
	C.elisacoreSetLikelyBranchWeights(context, branch, likely, unlikely)
}

func OptimizeIndexBounds(module ModuleRef, target TargetMachineRef) Unsigned {
	return C.elisacoreOptimizeIndexBounds(module, target)
}

func ValidatedIndexBounds(module ModuleRef) Unsigned {
	return C.elisacoreValidatedIndexBounds(module)
}

// SpecializeShortTrips calls elisacoreSpecializeShortTrips.
func SpecializeShortTrips(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreSpecializeShortTrips(module, targetMachine)
}

// OptimizeBoundedDivisionLoops calls elisacoreOptimizeBoundedDivisionLoops.
func OptimizeBoundedDivisionLoops(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreOptimizeBoundedDivisionLoops(module, targetMachine)
}

// UnrollLaggedRecurrences calls elisacoreUnrollLaggedRecurrences.
func UnrollLaggedRecurrences(module ModuleRef) Unsigned {
	return C.elisacoreUnrollLaggedRecurrences(module)
}

// BoundedLoopUnswitch calls elisacoreBoundedLoopUnswitch.
func BoundedLoopUnswitch(module ModuleRef) Unsigned {
	return C.elisacoreBoundedLoopUnswitch(module)
}

// PackPrivateBoolArrays calls elisacorePackPrivateBoolArrays.
func PackPrivateBoolArrays(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacorePackPrivateBoolArrays(module, targetMachine)
}

// FastCheckedMul calls elisacoreFastCheckedMul.
func FastCheckedMul(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreFastCheckedMul(module, targetMachine)
}

// ProveSqrtNonNaN calls elisacoreProveSqrtNonNaN.
func ProveSqrtNonNaN(module ModuleRef) Unsigned {
	return C.elisacoreProveSqrtNonNaN(module)
}

// OptimizeSqrtNonNaN calls elisacoreOptimizeSqrtNonNaN.
func OptimizeSqrtNonNaN(module ModuleRef, targetMachine TargetMachineRef) Unsigned {
	return C.elisacoreOptimizeSqrtNonNaN(module, targetMachine)
}

// BiasValidationReturns calls elisacoreBiasValidationReturns.
func BiasValidationReturns(module ModuleRef) Unsigned {
	return C.elisacoreBiasValidationReturns(module)
}
