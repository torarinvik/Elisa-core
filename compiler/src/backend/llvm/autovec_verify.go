//go:build cgo

package llvm

/*
#include <stdlib.h>
#include <string.h>
#include <llvm-c/Core.h>
#include <llvm-c/DebugInfo.h>

// elisacoreTagAutovecLoop attaches `!llvm.loop` metadata to a loop's latch branch carrying an
// `elisa.autovec.expected` marker plus the source position. The marker rides in the IR, so it
// survives inlining (unlike a held function reference) and lets a post-optimization pass identify
// a comprehension build loop that was lowered to be vectorizable but failed to auto-vectorize.
static void elisacoreTagAutovecLoop(LLVMContextRef ctx, LLVMValueRef branchInst, const char *posText, const char *reasonText) {
	if (ctx == NULL || branchInst == NULL || posText == NULL) {
		return;
	}
	if (reasonText == NULL) {
		reasonText = "";
	}
	LLVMMetadataRef markerName = LLVMMDStringInContext2(ctx, "elisa.autovec.expected", 22);
	LLVMMetadataRef posMD = LLVMMDStringInContext2(ctx, posText, strlen(posText));
	LLVMMetadataRef reasonMD = LLVMMDStringInContext2(ctx, reasonText, strlen(reasonText));
	LLVMMetadataRef markerOps[3] = {markerName, posMD, reasonMD};
	LLVMMetadataRef markerNode = LLVMMDNodeInContext2(ctx, markerOps, 3);

	// Loop metadata must be a distinct, self-referential node: !{ self, <props...> }. Build it with
	// a temporary first operand, then RAUW the temporary to the node itself (which also deletes it).
	LLVMMetadataRef temp = LLVMTemporaryMDNode(ctx, NULL, 0);
	LLVMMetadataRef loopOps[2] = {temp, markerNode};
	LLVMMetadataRef loopID = LLVMMDNodeInContext2(ctx, loopOps, 2);
	LLVMMetadataReplaceAllUsesWith(temp, loopID);

	unsigned kind = LLVMGetMDKindIDInContext(ctx, "llvm.loop", 9);
	LLVMSetMetadata(branchInst, kind, LLVMMetadataAsValue(ctx, loopID));
}

static unsigned elisacoreLoopMDKind(LLVMContextRef ctx) {
	return LLVMGetMDKindIDInContext(ctx, "llvm.loop", 9);
}

// LLVM also attaches `llvm.loop.isvectorized` to scalar unrolled remainder loops. Treat that
// marker as proof of vectorization only when the loop latch's block actually contains a vector
// typed instruction; otherwise -Wperf would silently bless a scalar unroll as SIMD.
static int elisacoreBasicBlockHasVectorInstruction(LLVMBasicBlockRef block) {
	if (block == NULL) {
		return 0;
	}
	for (LLVMValueRef inst = LLVMGetFirstInstruction(block); inst != NULL; inst = LLVMGetNextInstruction(inst)) {
		LLVMTypeRef resultType = LLVMTypeOf(inst);
		if (resultType != NULL && LLVMGetTypeKind(resultType) == LLVMVectorTypeKind) {
			return 1;
		}
		unsigned operands = LLVMGetNumOperands(inst);
		for (unsigned i = 0; i < operands; i++) {
			LLVMValueRef operand = LLVMGetOperand(inst, i);
			LLVMTypeRef operandType = operand == NULL ? NULL : LLVMTypeOf(operand);
			if (operandType != NULL && LLVMGetTypeKind(operandType) == LLVMVectorTypeKind) {
				return 1;
			}
		}
	}
	return 0;
}

static int elisacoreFunctionHasVectorInstruction(LLVMValueRef function) {
	if (function == NULL) {
		return 0;
	}
	for (LLVMBasicBlockRef block = LLVMGetFirstBasicBlock(function); block != NULL; block = LLVMGetNextBasicBlock(block)) {
		if (elisacoreBasicBlockHasVectorInstruction(block)) {
			return 1;
		}
	}
	return 0;
}
*/
import "C"

// InspectAutovecLoopMetadata walks a loop-id MDNode's property operands, returning the marker's
// embedded source position (if present), whether the marker is present, and whether the loop also
// carries `llvm.loop.isvectorized`.
func InspectAutovecLoopMetadata(loopMD ValueRef) (pos string, reason string, marked bool, vectorized bool) {
	ops := MdNodeOperands(loopMD)
	// Operand 0 is the self-reference; properties follow.
	for i := 1; i < len(ops); i++ {
		prop := ops[i]
		if C.LLVMIsAMDNode(prop) == nil {
			continue
		}
		propOps := MdNodeOperands(prop)
		if len(propOps) == 0 {
			continue
		}
		name, ok := MdStringValue(propOps[0])
		if !ok {
			continue
		}
		switch name {
		case "elisa.autovec.expected":
			marked = true
			if len(propOps) >= 2 {
				if p, ok := MdStringValue(propOps[1]); ok {
					pos = p
				}
			}
			if len(propOps) >= 3 {
				if r, ok := MdStringValue(propOps[2]); ok {
					reason = r
				}
			}
		case "llvm.loop.isvectorized":
			vectorized = true
		}
	}
	return pos, reason, marked, vectorized
}

// MdNodeOperands returns the operands of an MDNode-as-value, or nil if it is not a node.
func MdNodeOperands(v ValueRef) []ValueRef {
	if v == nil || C.LLVMIsAMDNode(v) == nil {
		return nil
	}
	n := int(C.LLVMGetMDNodeNumOperands(v))
	if n == 0 {
		return nil
	}
	ops := make([]C.LLVMValueRef, n)
	C.LLVMGetMDNodeOperands(v, &ops[0])
	return ops
}

// MdStringValue reads an MDString-as-value, returning ok=false if it is not a string.
func MdStringValue(v ValueRef) (string, bool) {
	if v == nil {
		return "", false
	}
	var length C.unsigned
	cs := C.LLVMGetMDString(v, &length)
	if cs == nil {
		return "", false
	}
	return C.GoStringN(cs, C.int(length)), true
}

// TagAutovecLoop calls elisacoreTagAutovecLoop.
func TagAutovecLoop(context ContextRef, branchInst ValueRef, posText *Char, reasonText *Char) {
	C.elisacoreTagAutovecLoop(context, branchInst, posText, reasonText)
}

// LoopMDKind calls elisacoreLoopMDKind.
func LoopMDKind(context ContextRef) Unsigned {
	return C.elisacoreLoopMDKind(context)
}

// GetFirstFunction calls LLVMGetFirstFunction.
func GetFirstFunction(module ModuleRef) ValueRef {
	return C.LLVMGetFirstFunction(module)
}

// GetNextFunction calls LLVMGetNextFunction.
func GetNextFunction(value ValueRef) ValueRef {
	return C.LLVMGetNextFunction(value)
}

// GetFirstBasicBlock calls LLVMGetFirstBasicBlock.
func GetFirstBasicBlock(value ValueRef) BlockRef {
	return C.LLVMGetFirstBasicBlock(value)
}

// GetMetadata calls LLVMGetMetadata.
func GetMetadata(value ValueRef, kindID Unsigned) ValueRef {
	return C.LLVMGetMetadata(value, kindID)
}

// BasicBlockHasVectorInstruction calls elisacoreBasicBlockHasVectorInstruction.
func BasicBlockHasVectorInstruction(block BlockRef) Int {
	return C.elisacoreBasicBlockHasVectorInstruction(block)
}

// FunctionHasVectorInstruction calls elisacoreFunctionHasVectorInstruction.
func FunctionHasVectorInstruction(function ValueRef) Int {
	return C.elisacoreFunctionHasVectorInstruction(function)
}
