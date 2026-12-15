//go:build cgo

// The entry points of the resumable effect lowering and what its parts share.

#include "resumable.h"

#include <cstring>
#include <llvm-c/Core.h>
#include <llvm/ADT/StringSwitch.h>
#include <llvm/IR/PassManager.h>
#include <llvm/Passes/PassBuilder.h>
#include <llvm/Support/CBindingWrapping.h>

using namespace llvm;

namespace elisa::resumable {

Role roleOf(const Function &F) {
  return StringSwitch<Role>(F.getFnAttribute("elisa.effect").getValueAsString())
      .Case("resumable", Role::Resumable)
      .Case("suspend", Role::Suspend)
      .Case("cancelled", Role::Cancelled)
      .Case("begin", Role::Begin)
      .Case("run", Role::Run)
      .Case("capture", Role::Capture)
      .Case("argument", Role::Argument)
      .Case("reads", Role::Reads)
      .Case("answers", Role::Answers)
      .Case("reply", Role::Reply)
      .Case("result", Role::Result)
      .Case("region", Role::Region)
      .Case("cancel", Role::Cancel)
      .Case("undriven", Role::Undriven)
      .Case("dispatches", Role::Dispatches)
      .Case("unused", Role::Unused)
      .Default(Role::None);
}

static StringRef fact(const Function &F, StringRef Key) {
  return F.getFnAttribute(("elisa.effect." + Key).str()).getValueAsString();
}

unsigned factNumber(const Function &F, StringRef Key) {
  unsigned Number = 0;
  fact(F, Key).getAsInteger(10, Number);
  return Number;
}

Function *factFunction(const Function &F, StringRef Key) {
  StringRef Name = fact(F, Key);
  return Name.empty() ? nullptr : F.getParent()->getFunction(Name);
}

Function *calledFunction(const Instruction &I) {
  auto *Call = dyn_cast<CallInst>(&I);
  return Call ? Call->getCalledFunction() : nullptr;
}

BasicBlock *splitAfter(CallInst *Call) {
  BasicBlock *Block = Call->getParent();
  auto *Continuation = BasicBlock::Create(Call->getContext(), "resumable.continue",
                                          Block->getParent(), Block->getNextNode());
  Continuation->splice(Continuation->end(), Block, std::next(Call->getIterator()), Block->end());
  if (Continuation->getTerminatorOrNull())
    Continuation->replaceSuccessorsPhiUsesWith(Block, Continuation);
  return Continuation;
}

bool Signature::isFallible() const { return F.hasFnAttribute("elisa.effect.value.units"); }

bool Signature::returnsThroughPointer() const {
  return isFallible() || F.arg_size() && F.hasParamAttribute(0, Attribute::StructRet);
}

Type *Signature::resultType() const {
  if (isFallible())
    return ArrayType::get(Type::getIntNTy(F.getContext(), 8 * factNumber(F, "value.unit")),
                          factNumber(F, "value.units"));
  return returnsThroughPointer() ? F.getParamStructRetType(0) : F.getReturnType();
}

Type *Signature::parameterType(unsigned Index) const {
  Type *Pointed = F.getParamByValType(Index);
  return Pointed ? Pointed : F.getArg(Index)->getType();
}

std::optional<unsigned> Signature::regionParameter() const {
  if (!F.hasFnAttribute("elisa.effect.region"))
    return std::nullopt;
  return factNumber(F, "region");
}

Lowering::Lowering(Module &M)
    : M(M), C(M.getContext()), DL(M.getDataLayout()), Pointer(PointerType::getUnqual(C)),
      Word(Type::getInt64Ty(C)), Size(DL.getIntPtrType(C)) {
  SmallVector<Type *, HeaderFieldCount> Fields;
  for (unsigned Field = 0; Field < HeaderFieldCount; ++Field)
    Fields.push_back(headerFieldType(HeaderField(Field)));
  Header = StructType::get(C, Fields);
}

bool Lowering::refuse(const Twine &Reason) {
  if (Refusal.empty())
    Refusal = Reason.str();
  return false;
}

StructType *Lowering::recordType(Function &Suspend) {
  Signature Operation(Suspend);
  SmallVector<Type *, 8> Fields;
  for (unsigned Index = Operation.firstParameter(); Index < Suspend.arg_size(); ++Index)
    Fields.push_back(Operation.parameterType(Index));
  if (Fields.empty())
    Fields.push_back(Type::getInt8Ty(C));
  return StructType::get(C, Fields);
}

Type *Lowering::headerFieldType(HeaderField Field) {
  return Field == Operation ? static_cast<Type *>(Word) : Pointer;
}

Value *Lowering::headerField(IRBuilder<> &B, Value *Delimiter, HeaderField Field) {
  return B.CreateStructGEP(Header, Delimiter, Field);
}

Value *Lowering::loadHeader(IRBuilder<> &B, Value *Delimiter, HeaderField Field) {
  return B.CreateLoad(headerFieldType(Field), headerField(B, Delimiter, Field));
}

void Lowering::storeHeader(IRBuilder<> &B, Value *Delimiter, HeaderField Field, Value *V) {
  B.CreateStore(V, headerField(B, Delimiter, Field));
}

void Lowering::copyValue(IRBuilder<> &B, Value *Destination, Value *Source, Type *T) {
  Align Alignment = DL.getABITypeAlign(T);
  B.CreateMemCpy(Destination, Alignment, Source, Alignment, DL.getTypeStoreSize(T).getFixedValue());
}

// Store the value of F's parameter Index, given as V, at Destination.
void Lowering::storeParameter(IRBuilder<> &B, Function &F, unsigned Index, Value *V, Value *Destination) {
  if (Type *Pointed = F.getParamByValType(Index))
    copyValue(B, Destination, V, Pointed);
  else
    B.CreateStore(V, Destination);
}

CallInst *Lowering::callRuntime(IRBuilder<> &B, StringRef Name, Type *Result, ArrayRef<Value *> Arguments) {
  SmallVector<Type *, 2> Types;
  for (Value *Argument : Arguments)
    Types.push_back(Argument->getType());
  FunctionType *T = FunctionType::get(Result, Types, false);
  return B.CreateCall(T, M.getOrInsertFunction(Name, T).getCallee(), Arguments);
}

unsigned Lowering::run() {
  SmallVector<Function *, 16> Resumable, Placeholders, Drivers, Removed;
  for (Function &F : M) {
    switch (Role R = roleOf(F)) {
    case Role::None:
      break;
    case Role::Resumable:
      Resumable.push_back(&F);
      Removed.push_back(&F);
      break;
    case Role::Unused:
    case Role::Suspend:
    case Role::Cancelled:
      Removed.push_back(&F);
      break;
    case Role::Dispatches:
      if (!F.isDeclaration() && F.hasFnAttribute(StoreFact))
        Drivers.push_back(&F);
      break;
    default:
      if (!F.isDeclaration())
        Placeholders.push_back(&F);
    }
  }
  for (Function *F : Resumable) {
    Function *Entry = declareCoroutine(*F);
    if (!Entry)
      return 0;
    Coroutines[F] = Entry;
  }
  SmallVector<Frame, 16> Frames;
  for (Function *F : Resumable)
    if (!F->isDeclaration())
      Frames.push_back(buildFrame(*F, *Coroutines[F]));
  for (const Frame &Frame : Frames)
    if (!rewriteCalls(Frame))
      return 0;
  for (Function *F : Placeholders)
    if (!buildPlaceholder(*F, roleOf(*F)))
      return 0;
  for (Function *F : Drivers)
    if (!handOnStore(*F))
      return 0;
  for (Function *F : Removed)
    F->deleteBody();
  for (Function *F : Removed) {
    if (!F->use_empty()) {
      refuse(F->getName() + " is used outside the computation it belongs to");
      return 0;
    }
    F->eraseFromParent();
  }
  return Removed.size() + Placeholders.size();
}

static bool needsGuard(const Instruction &I) {
  if (I.getMetadata(GuardedMetadata))
    return false;
  if (isResumableIndirectCall(I))
    return true;
  Function *Callee = calledFunction(I);
  if (!Callee)
    return false;
  Role CalleeRole = roleOf(*Callee);
  return CalleeRole == Role::Resumable || CalleeRole == Role::Suspend;
}

static Function *cancelledFunction(Module &M) {
  if (Function *Existing = M.getFunction(CancelledName))
    return Existing;
  Function *F = Function::Create(FunctionType::get(Type::getInt1Ty(M.getContext()), false),
                                 GlobalValue::ExternalLinkage, CancelledName, &M);
  F->addFnAttr("elisa.effect", "cancelled");
  return F;
}

} // namespace elisa::resumable

using namespace elisa::resumable;

extern "C" void elisacoreMarkResumableFrameArena(LLVMValueRef AllocaRef) {
  auto *Alloca = unwrap<AllocaInst>(AllocaRef);
  Alloca->setMetadata(FrameArenaMetadata, MDNode::get(Alloca->getContext(), {}));
}

extern "C" void elisacoreMarkIndirectResumableCall(LLVMValueRef CallRef) {
  auto *Call = unwrap<CallInst>(CallRef);
  Call->setMetadata(IndirectMetadata, MDNode::get(Call->getContext(), {}));
}

extern "C" unsigned elisacoreSuspendingCalls(LLVMValueRef FunctionRef, LLVMValueRef *Calls, unsigned Capacity) {
  unsigned Count = 0;
  for (BasicBlock &Block : *unwrap<Function>(FunctionRef))
    for (Instruction &I : Block)
      if (needsGuard(I)) {
        if (Count < Capacity)
          Calls[Count] = wrap(&I);
        ++Count;
      }
  return Count;
}

// Ask after a call that can suspend whether the frame is being cancelled. Returns the block
// to leave the function from when it is, and in Continuation where it goes on otherwise.
extern "C" LLVMBasicBlockRef elisacoreGuardSuspension(LLVMValueRef CallRef, LLVMBasicBlockRef *Continuation) {
  auto *Call = unwrap<CallInst>(CallRef);
  LLVMContext &C = Call->getContext();
  Call->setMetadata(GuardedMetadata, MDNode::get(C, {}));
  BasicBlock *Block = Call->getParent();
  BasicBlock *Following = splitAfter(Call);
  auto *Cancelled = BasicBlock::Create(C, "resumable.cancelled", Block->getParent());
  IRBuilder<> B(Block);
  B.SetCurrentDebugLocation(Call->getDebugLoc());
  B.CreateCondBr(B.CreateCall(cancelledFunction(*Call->getModule())), Cancelled, Following);
  *Continuation = wrap(Following);
  return wrap(Cancelled);
}

// Returns null, or why the module cannot be lowered, to be freed by the caller.
extern "C" char *elisacoreLowerResumableEffects(LLVMModuleRef ModuleRef) {
  Module &M = *unwrap(ModuleRef);
  Lowering Pass(M);
  unsigned Replaced = Pass.run();
  if (!Pass.Refusal.empty())
    return strdup(Pass.Refusal.c_str());
  if (!Replaced)
    return nullptr;
  PassBuilder Builder;
  LoopAnalysisManager Loops;
  FunctionAnalysisManager Functions;
  CGSCCAnalysisManager Components;
  ModuleAnalysisManager Modules;
  Builder.registerModuleAnalyses(Modules);
  Builder.registerCGSCCAnalyses(Components);
  Builder.registerFunctionAnalyses(Functions);
  Builder.registerLoopAnalyses(Loops);
  Builder.crossRegisterProxies(Loops, Functions, Components, Modules);
  ModulePassManager Passes;
  if (Error Failure = Builder.parsePassPipeline(Passes, "coro-early,cgscc(coro-split),coro-cleanup"))
    return strdup(toString(std::move(Failure)).c_str());
  Passes.run(M, Modules);
  return nullptr;
}
