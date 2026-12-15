//go:build cgo

package llvm

/*
#include <llvm-c/Core.h>
void elisa_coreSetBranchWeights(LLVMValueRef branch, LLVMContextRef ctx, unsigned trueWeight, unsigned falseWeight);

// These calls synchronously consume pointer arrays and copy their LLVM handles
// into C++-owned operands. They retain neither the caller's array nor its name
// buffer. The compiler installs no Go LLVM diagnostic/yield callbacks.
// Keep this list narrow: owning-buffer and callback-registration APIs do not
// have the same contract. Both hints are needed for Go's nonescaping wrapper.
#cgo noescape LLVMAddIncoming
#cgo nocallback LLVMAddIncoming
#cgo noescape LLVMBuildGEP2
#cgo nocallback LLVMBuildGEP2
#cgo noescape LLVMBuildInBoundsGEP2
#cgo nocallback LLVMBuildInBoundsGEP2

// elisacoreValueIsTriviallyValidPtr reports whether an LLVM value used as a load
// address is provably a valid (non-null, non-near-null) pointer at compile time, so
// the null-deref guard can skip it: stack slots (alloca), module globals/functions,
// and constants (e.g. a constant GEP off a global) all have addresses far from the
// near-null zone. Pointers derived at runtime (GEP off a loaded base, inttoptr, call
// results) return 0 and get guarded.
static int elisacoreValueIsTriviallyValidPtr(LLVMValueRef v) {
	if (v == NULL) {
		return 1;
	}
	if (LLVMIsAAllocaInst(v) != NULL) {
		return 1;
	}
	if (LLVMIsAGlobalValue(v) != NULL) {
		return 1;
	}
	if (LLVMIsConstant(v)) {
		return 1;
	}
	return 0;
}

// Allow FP contraction (a*b+c -> fma) on a floating-point instruction. Only the AllowContract flag
// is set; no reassociation / no-nan / no-inf. The default tier stamps it on a multiply and the
// add/sub that consumes it directly in the same expression only (see fpAddSub), which is clang's
// -ffp-contract=on: a product that went through a local is never fused into a later statement.
static void elisacoreSetFPContract(LLVMValueRef v) {
	if (v != NULL && LLVMCanValueUseFastMathFlags(v)) {
		LLVMSetFastMathFlags(v, LLVMFastMathAllowContract);
	}
}

// Allow reciprocal formation (a/b -> a * (1/b)) on a division, without contraction. This is the
// default tier for fdiv: LICM can still hoist a loop-invariant divisor's reciprocal, but the
// resulting multiply cannot fuse into an add from another statement.
static void elisacoreSetFPReciprocal(LLVMValueRef v) {
	if (v != NULL && LLVMCanValueUseFastMathFlags(v)) {
		LLVMSetFastMathFlags(v, LLVMFastMathAllowReciprocal);
	}
}

// Whether v is an fmul instruction (not a folded constant).
static int elisacoreIsFMul(LLVMValueRef v) {
	return v != NULL && LLVMIsAInstruction(v) != NULL && LLVMGetInstructionOpcode(v) == LLVMFMul;
}

// Allow reassociation + contraction on an FP instruction, WITHOUT nnan/ninf/nsz. This is the
// "defined tree-order reduction" tier: it lets the vectorizer re-bracket a reduction into parallel
// partial sums (SIMD tree reduction) while leaving NaN/Inf/signed-zero behaviour at IEEE. Used on a
// comprehension fold's accumulator update — a fold's reduction order is defined as a tree, not strict
// left-to-right, so this reassociation is the defined semantics, not an unsafe opt-in (docs/79).
static void elisacoreSetFPReassoc(LLVMValueRef v) {
	if (v != NULL && LLVMCanValueUseFastMathFlags(v)) {
		LLVMSetFastMathFlags(v, LLVMFastMathAllowReassoc | LLVMFastMathAllowContract);
	}
}

// Set ALL fast-math flags (reassoc, nnan, ninf, nsz, arcp, contract) on an FP instruction, matching
// clang -ffast-math. Enables FP reassociation -> auto-vectorization of reduction/elementwise loops.
// Used only inside functions annotated @fast_math (opt-in; reorders FP, results may differ).
static void elisacoreSetFPFast(LLVMValueRef v) {
	if (v != NULL && LLVMCanValueUseFastMathFlags(v)) {
		LLVMSetFastMathFlags(v, LLVMFastMathAll);
	}
}
*/
import "C"

// Keep LLVM handle identity while letting emitters that only use these operations
// compile as ordinary Go. Cgo processes the shared binding rather than each user.
type ValueRef = C.LLVMValueRef

type TypeRef = C.LLVMTypeRef

type BlockRef = C.LLVMBasicBlockRef

type BuilderRef = C.LLVMBuilderRef

type ContextRef = C.LLVMContextRef

type MetadataRef = C.LLVMMetadataRef

type Char = C.char

type Unsigned = C.unsigned

type UnsignedLongLong = C.ulonglong

type Bool = C.LLVMBool

func BuildStore(builder BuilderRef, value, pointer ValueRef) ValueRef {
	return C.LLVMBuildStore(builder, value, pointer)
}

func BuildZExt(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildZExt(builder, value, typ, name)
}

func ConstInt(typ TypeRef, value UnsignedLongLong, signExtend Bool) ValueRef {
	return C.LLVMConstInt(typ, value, signExtend)
}

func BuildExtractValue(builder BuilderRef, aggregate ValueRef, index Unsigned, name *Char) ValueRef {
	return C.LLVMBuildExtractValue(builder, aggregate, index, name)
}

func GetInsertBlock(builder BuilderRef) BlockRef {
	return C.LLVMGetInsertBlock(builder)
}

func AppendBasicBlockInContext(context ContextRef, function ValueRef, name *Char) BlockRef {
	return C.LLVMAppendBasicBlockInContext(context, function, name)
}

func BuildCondBr(builder BuilderRef, condition ValueRef, yes, no BlockRef) ValueRef {
	return C.LLVMBuildCondBr(builder, condition, yes, no)
}

func PositionBuilderAtEnd(builder BuilderRef, block BlockRef) {
	C.LLVMPositionBuilderAtEnd(builder, block)
}

func BuildBr(builder BuilderRef, block BlockRef) ValueRef {
	return C.LLVMBuildBr(builder, block)
}

func BuildStructGEP2(builder BuilderRef, typ TypeRef, pointer ValueRef, index Unsigned, name *Char) ValueRef {
	return C.LLVMBuildStructGEP2(builder, typ, pointer, index, name)
}

func GetUndef(typ TypeRef) ValueRef {
	return C.LLVMGetUndef(typ)
}

func BuildLoad2(builder BuilderRef, typ TypeRef, pointer ValueRef, name *Char) ValueRef {
	return C.LLVMBuildLoad2(builder, typ, pointer, name)
}

func BuildUnreachable(builder BuilderRef) ValueRef {
	return C.LLVMBuildUnreachable(builder)
}

func BuildInsertValue(builder BuilderRef, aggregate, value ValueRef, index Unsigned, name *Char) ValueRef {
	return C.LLVMBuildInsertValue(builder, aggregate, value, index, name)
}

func ConstNull(typ TypeRef) ValueRef {
	return C.LLVMConstNull(typ)
}

func BuildGEP2(builder BuilderRef, typ TypeRef, pointer ValueRef, indices *ValueRef, count Unsigned, name *Char) ValueRef {
	return C.LLVMBuildGEP2(builder, typ, pointer, indices, count, name)
}

func BuildInBoundsGEP2(builder BuilderRef, typ TypeRef, pointer ValueRef, indices *ValueRef, count Unsigned, name *Char) ValueRef {
	return C.LLVMBuildInBoundsGEP2(builder, typ, pointer, indices, count, name)
}

func IsAConstantExpr(value ValueRef) ValueRef {
	return C.LLVMIsAConstantExpr(value)
}

func GetGEPSourceElementType(gep ValueRef) TypeRef {
	return C.LLVMGetGEPSourceElementType(gep)
}

func BuildUDiv(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildUDiv(builder, left, right, name)
}

func BuildRet(builder BuilderRef, value ValueRef) ValueRef {
	return C.LLVMBuildRet(builder, value)
}

func BuildRetVoid(builder BuilderRef) ValueRef { return C.LLVMBuildRetVoid(builder) }

func BuildPtrToInt(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildPtrToInt(builder, value, typ, name)
}

func BuildAdd(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildAdd(builder, left, right, name)
}

func BuildMul(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildMul(builder, left, right, name)
}

func BuildOr(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildOr(builder, left, right, name)
}

func BuildShl(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildShl(builder, left, right, name)
}

func BuildPhi(builder BuilderRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildPhi(builder, typ, name)
}

func AddIncoming(phi ValueRef, values *ValueRef, blocks *BlockRef, count Unsigned) {
	C.LLVMAddIncoming(phi, values, blocks, count)
}

func BuildSwitch(builder BuilderRef, value ValueRef, fallback BlockRef, count Unsigned) ValueRef {
	return C.LLVMBuildSwitch(builder, value, fallback, count)
}

func AddCase(branch, value ValueRef, block BlockRef) {
	C.LLVMAddCase(branch, value, block)
}

func BuildCall2(builder BuilderRef, typ TypeRef, callee ValueRef, arguments *ValueRef, count Unsigned, name *Char) ValueRef {
	return C.LLVMBuildCall2(builder, typ, callee, arguments, count, name)
}

func SetInstructionCallConv(call ValueRef, convention Unsigned) {
	C.LLVMSetInstructionCallConv(call, convention)
}

type IntPredicate = C.LLVMIntPredicate

const (
	IntEQ  = C.LLVMIntEQ
	IntNE  = C.LLVMIntNE
	IntULT = C.LLVMIntULT
	IntULE = C.LLVMIntULE
	IntUGT = C.LLVMIntUGT
	IntUGE = C.LLVMIntUGE
	IntSLE = C.LLVMIntSLE
	IntSGE = C.LLVMIntSGE
	IntSGT = C.LLVMIntSGT
	IntSLT = C.LLVMIntSLT
)

func BuildICmp(builder BuilderRef, predicate IntPredicate, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildICmp(builder, predicate, left, right, name)
}

func BuildSelect(builder BuilderRef, condition, yes, no ValueRef, name *Char) ValueRef {
	return C.LLVMBuildSelect(builder, condition, yes, no, name)
}

func BuildAlloca(builder BuilderRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildAlloca(builder, typ, name)
}

func BuildAnd(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildAnd(builder, left, right, name)
}

func BuildSub(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildSub(builder, left, right, name)
}

func BuildNot(builder BuilderRef, value ValueRef, name *Char) ValueRef {
	return C.LLVMBuildNot(builder, value, name)
}

func BuildIntToPtr(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildIntToPtr(builder, value, typ, name)
}

func BuildIntCast2(builder BuilderRef, value ValueRef, typ TypeRef, signed Bool, name *Char) ValueRef {
	return C.LLVMBuildIntCast2(builder, value, typ, signed, name)
}

func GetBasicBlockTerminator(block BlockRef) ValueRef {
	return C.LLVMGetBasicBlockTerminator(block)
}

func BuildXor(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildXor(builder, left, right, name)
}

func BuildLShr(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildLShr(builder, left, right, name)
}

func BuildTrunc(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildTrunc(builder, value, typ, name)
}

func BuildBitCast(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildBitCast(builder, value, typ, name)
}

type RealPredicate = C.LLVMRealPredicate

const RealOEQ = C.LLVMRealOEQ

func BuildFCmp(builder BuilderRef, predicate RealPredicate, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFCmp(builder, predicate, left, right, name)
}

func BuildNeg(builder BuilderRef, value ValueRef, name *Char) ValueRef {
	return C.LLVMBuildNeg(builder, value, name)
}

func BuildGlobalStringPtr(builder BuilderRef, value, name *Char) ValueRef {
	return C.LLVMBuildGlobalStringPtr(builder, value, name)
}

func ConstNot(value ValueRef) ValueRef { return C.LLVMConstNot(value) }

func SetAlignment(value ValueRef, bytes Unsigned) { C.LLVMSetAlignment(value, bytes) }

func GetNumSuccessors(term ValueRef) Unsigned { return C.LLVMGetNumSuccessors(term) }

func GetSuccessor(term ValueRef, index Unsigned) BlockRef {
	return C.LLVMGetSuccessor(term, index)
}

func SetBranchWeights(branch ValueRef, context ContextRef, trueWeight, falseWeight Unsigned) {
	C.elisa_coreSetBranchWeights(branch, context, trueWeight, falseWeight)
}

func CreateBuilderInContext(context ContextRef) BuilderRef {
	return C.LLVMCreateBuilderInContext(context)
}

func DisposeBuilder(builder BuilderRef) {
	C.LLVMDisposeBuilder(builder)
}

func GetEntryBasicBlock(function ValueRef) BlockRef {
	return C.LLVMGetEntryBasicBlock(function)
}

func GetFirstInstruction(block BlockRef) ValueRef {
	return C.LLVMGetFirstInstruction(block)
}

func GetNextBasicBlock(block BlockRef) BlockRef {
	return C.LLVMGetNextBasicBlock(block)
}

func GetLastInstruction(block BlockRef) ValueRef {
	return C.LLVMGetLastInstruction(block)
}

func GetNextInstruction(instruction ValueRef) ValueRef {
	return C.LLVMGetNextInstruction(instruction)
}

func GetInstructionParent(instruction ValueRef) BlockRef {
	return C.LLVMGetInstructionParent(instruction)
}

func GetBasicBlockParent(block BlockRef) ValueRef {
	return C.LLVMGetBasicBlockParent(block)
}

func PositionBuilderBefore(builder BuilderRef, instruction ValueRef) {
	C.LLVMPositionBuilderBefore(builder, instruction)
}

func BuildSExt(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildSExt(builder, value, typ, name)
}

const (
	RealOGE = C.LLVMRealOGE
	RealOGT = C.LLVMRealOGT
	RealOLE = C.LLVMRealOLE
	RealOLT = C.LLVMRealOLT
	RealUNE = C.LLVMRealUNE
)

func BuildFNeg(builder BuilderRef, value ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFNeg(builder, value, name)
}

func BuildVAArg(builder BuilderRef, list ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildVAArg(builder, list, typ, name)
}

func BuildIsNull(builder BuilderRef, value ValueRef, name *Char) ValueRef {
	return C.LLVMBuildIsNull(builder, value, name)
}

func BuildURem(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildURem(builder, left, right, name)
}

func GetCondition(branch ValueRef) ValueRef {
	return C.LLVMGetCondition(branch)
}

func IsABranchInst(value ValueRef) ValueRef {
	return C.LLVMIsABranchInst(value)
}

func IsAConstantInt(value ValueRef) ValueRef {
	return C.LLVMIsAConstantInt(value)
}

func IsConditional(branch ValueRef) Bool {
	return C.LLVMIsConditional(branch)
}

func BuildAShr(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildAShr(builder, left, right, name)
}

func BuildFAdd(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFAdd(builder, left, right, name)
}

func BuildFDiv(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFDiv(builder, left, right, name)
}

func BuildFMul(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFMul(builder, left, right, name)
}

func BuildFSub(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildFSub(builder, left, right, name)
}

func BuildSDiv(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildSDiv(builder, left, right, name)
}

func BuildSRem(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildSRem(builder, left, right, name)
}

func GetOperand(value ValueRef, index Unsigned) ValueRef {
	return C.LLVMGetOperand(value, index)
}

func IsALoadInst(value ValueRef) ValueRef {
	return C.LLVMIsALoadInst(value)
}

// SetIsInBounds marks a GEP instruction in bounds. The builder folds an address
// with constant operands into a constant expression, which LLVM keeps once per set of
// operands and flags; changing its flags in place leaves it filed under the old ones,
// and removing it from that table when the module is disposed then writes past the
// table. Such an address keeps its flags here: build it in bounds instead.
func SetIsInBounds(value ValueRef, inBounds Bool) {
	if C.LLVMIsAGetElementPtrInst(value) == nil {
		return
	}
	C.LLVMSetIsInBounds(value, inBounds)
}

func ValueIsTriviallyValidPtr(value ValueRef) Int {
	return C.elisacoreValueIsTriviallyValidPtr(value)
}

func BuildNUWMul(builder BuilderRef, left, right ValueRef, name *Char) ValueRef {
	return C.LLVMBuildNUWMul(builder, left, right, name)
}

func SetFPContract(value ValueRef) {
	C.elisacoreSetFPContract(value)
}

func SetFPReciprocal(value ValueRef) {
	C.elisacoreSetFPReciprocal(value)
}

func IsFMul(value ValueRef) bool {
	return C.elisacoreIsFMul(value) != 0
}

func SetFPFast(value ValueRef) {
	C.elisacoreSetFPFast(value)
}

func SetFPReassoc(value ValueRef) {
	C.elisacoreSetFPReassoc(value)
}

func BuildFPExt(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildFPExt(builder, value, typ, name)
}

func BuildFPToSI(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildFPToSI(builder, value, typ, name)
}

func BuildFPToUI(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildFPToUI(builder, value, typ, name)
}

func BuildFPTrunc(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildFPTrunc(builder, value, typ, name)
}

func BuildSIToFP(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildSIToFP(builder, value, typ, name)
}

func BuildUIToFP(builder BuilderRef, value ValueRef, typ TypeRef, name *Char) ValueRef {
	return C.LLVMBuildUIToFP(builder, value, typ, name)
}

// The auto-arena cleanup analysis inspects uses without requiring its own cgo preamble.
type UseRef = C.LLVMUseRef

func GetFirstUse(value ValueRef) UseRef { return C.LLVMGetFirstUse(value) }

func GetNextUse(use UseRef) UseRef { return C.LLVMGetNextUse(use) }

func GetUser(use UseRef) ValueRef { return C.LLVMGetUser(use) }

func IsStore(value ValueRef) bool { return C.LLVMIsAStoreInst(value) != nil }

func IsCall(value ValueRef) bool { return C.LLVMIsACallInst(value) != nil }

func IsVolatile(value ValueRef) bool { return C.LLVMGetVolatile(value) != 0 }

func IsNonAtomic(value ValueRef) bool {
	return C.LLVMGetOrdering(value) == C.LLVMAtomicOrderingNotAtomic
}

func IsNull(value ValueRef) bool { return C.LLVMIsNull(value) != 0 }

func CalledValue(value ValueRef) ValueRef { return C.LLVMGetCalledValue(value) }

func NumCallArgs(value ValueRef) Unsigned { return C.LLVMGetNumArgOperands(value) }

func EraseInstruction(value ValueRef) { C.LLVMInstructionEraseFromParent(value) }

func BuildArrayAlloca(builder BuilderRef, typ TypeRef, count ValueRef, name *Char) ValueRef {
	return C.LLVMBuildArrayAlloca(builder, typ, count, name)
}
