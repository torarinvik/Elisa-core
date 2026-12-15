//go:build cgo

// Resumable functions as switched-resume coroutines. `f(parameters) -> T` becomes
// `f.resumable(delimiter, parameters, result) -> handle`, which keeps its locals in a
// frame:
//
//   - entry makes the frame and pushes its handle on the delimiter's `Top`;
//   - a return stores the value in `result`, pops `Top`, names itself in `Finished` and
//     takes the final suspension;
//   - a call of another resumable function runs that function's ramp. When it returned
//     there its frame is destroyed at once, otherwise this frame suspends and the driver
//     resumes it after the callee returned;
//   - a call of an operation publishes its arguments, its reply slot and its number in
//     the delimiter and suspends until a reply was written;
//   - a frame destroyed at one of these suspensions, by a cancellation, sets `Cancelling`
//     and continues after the call, where the guard the code generator placed runs the
//     body's cleanup and returns. That return releases the frame.

#include "resumable.h"

#include <llvm/IR/DebugInfoMetadata.h>
#include <llvm/IR/Intrinsics.h>

using namespace llvm;

namespace elisa::resumable {

// Facts about the original function that do not hold for its coroutine.
static void copyTargetAttributes(Function &From, Function &To) {
  for (Attribute A : From.getAttributes().getFnAttrs()) {
    if (A.isStringAttribute() && !A.getKindAsString().starts_with("elisa.effect"))
      To.addFnAttr(A);
  }
  To.addFnAttr(Attribute::NoUnwind);
}

static FunctionType *coroutineEntryType(FunctionType *Source, Type *Pointer) {
  SmallVector<Type *, 8> Parameters{Pointer};
  append_range(Parameters, Source->params());
  if (!Source->getReturnType()->isVoidTy())
    Parameters.push_back(Pointer);
  return FunctionType::get(Pointer, Parameters, false);
}

Function *Lowering::declareCoroutine(Function &F) {
  FunctionType *EntryType = coroutineEntryType(F.getFunctionType(), Pointer);
  std::string EntryName = (F.getName() + ".resumable").str();
  Function *Coroutine = M.getFunction(EntryName);
  if (Coroutine && Coroutine->hasFnAttribute(EntryDeclaration)) {
    if (!Coroutine->isDeclaration() || Coroutine->getFunctionType() != EntryType ||
        Coroutine->getAddressSpace() != F.getAddressSpace()) {
      refuse("invalid forward coroutine declaration for " + F.getName());
      return nullptr;
    }
    Coroutine->removeFnAttr(EntryDeclaration);
    Coroutine->setLinkage(F.getLinkage());
  } else {
    Coroutine = Function::Create(EntryType, F.getLinkage(), F.getAddressSpace(), EntryName, &M);
  }
  copyTargetAttributes(F, *Coroutine);
  return Coroutine;
}

Value *Lowering::allocateFrame(IRBuilder<> &B, Value *Delimiter) {
  Function *F = B.GetInsertBlock()->getParent();
  Value *Bytes = B.CreateIntrinsic(Intrinsic::coro_size, {Size}, {});
  Value *ArenaMemory = loadHeader(B, Delimiter, ArenaTop);
  Value *Rounded = B.CreateAnd(B.CreateAdd(Bytes, ConstantInt::get(Size, UnitBytes - 1)),
                               ConstantInt::get(Size, -int64_t(UnitBytes), true));
  Value *Next = B.CreatePtrAdd(ArenaMemory, Rounded);
  Value *Fits = B.CreateICmpULE(Next, loadHeader(B, Delimiter, ArenaEnd));
  auto *FromArena = BasicBlock::Create(C, "resumable.frame.arena", F);
  auto *FromHeap = BasicBlock::Create(C, "resumable.frame.heap", F);
  auto *Ready = BasicBlock::Create(C, "resumable.frame.ready", F);
  B.CreateCondBr(Fits, FromArena, FromHeap);
  B.SetInsertPoint(FromArena);
  storeHeader(B, Delimiter, ArenaTop, Next);
  B.CreateBr(Ready);
  B.SetInsertPoint(FromHeap);
  Value *HeapMemory = callRuntime(B, "malloc", Pointer, {Bytes});
  B.CreateBr(Ready);
  B.SetInsertPoint(Ready);
  PHINode *Memory = B.CreatePHI(Pointer, 2);
  Memory->addIncoming(ArenaMemory, FromArena);
  Memory->addIncoming(HeapMemory, FromHeap);
  return Memory;
}

void Lowering::releaseFrame(IRBuilder<> &B, Value *Delimiter, Value *Memory, BasicBlock *After) {
  Function *F = B.GetInsertBlock()->getParent();
  Value *End = loadHeader(B, Delimiter, ArenaEnd);
  Value *Base = B.CreatePtrAdd(End, ConstantInt::get(Size, -int64_t(FrameArenaUnits * UnitBytes), true));
  Value *Inside = B.CreateAnd(B.CreateICmpUGE(Memory, Base), B.CreateICmpULT(Memory, End));
  auto *ToArena = BasicBlock::Create(C, "resumable.release.arena", F);
  auto *ToHeap = BasicBlock::Create(C, "resumable.release.heap", F);
  B.CreateCondBr(Inside, ToArena, ToHeap);
  B.SetInsertPoint(ToArena);
  storeHeader(B, Delimiter, ArenaTop, Memory);
  B.CreateBr(After);
  B.SetInsertPoint(ToHeap);
  callRuntime(B, "free", B.getVoidTy(), {Memory});
  B.CreateBr(After);
}

Lowering::Frame Lowering::buildFrame(Function &F, Function &Coroutine) {
  Coroutine.addFnAttr(Attribute::PresplitCoroutine);
  Coroutine.setSubprogram(F.getSubprogram());
  F.setSubprogram(nullptr);
  SmallVector<BasicBlock *, 32> Blocks;
  for (BasicBlock &Block : F)
    Blocks.push_back(&Block);
  BasicBlock *Body = Blocks.front();
  Coroutine.splice(Coroutine.end(), &F);
  auto *Entry = BasicBlock::Create(C, "resumable.entry", &Coroutine, Body);
  IRBuilder<> B(Entry);
  if (DISubprogram *Subprogram = Coroutine.getSubprogram())
    B.SetCurrentDebugLocation(DILocation::get(C, Subprogram->getScopeLine(), 0, Subprogram));

  // The coroutine passes place the static allocas of the entry block in the frame.
  SmallVector<AllocaInst *, 2> FrameArenas;
  for (Instruction &I : make_early_inc_range(*Body)) {
    if (auto *Alloca = dyn_cast<AllocaInst>(&I); Alloca && isa<Constant>(Alloca->getArraySize())) {
      if (Alloca->getMetadata(FrameArenaMetadata))
        FrameArenas.push_back(Alloca);
      Alloca->moveBefore(*Entry, Entry->end());
    }
  }
  B.SetInsertPoint(Entry);
  Frame Result;
  Result.Coroutine = &Coroutine;
  Result.Delimiter = Coroutine.getArg(0);
  Result.Previous = B.CreateAlloca(Pointer, nullptr, "resumable.previous");
  Result.Cancelling = B.CreateAlloca(B.getInt1Ty(), nullptr, "resumable.cancelling");
  SmallVector<std::pair<unsigned, AllocaInst *>, 4> Copies;
  for (unsigned Index = 0; Index < F.arg_size(); ++Index) {
    Value *Replacement = Coroutine.getArg(Index + 1);
    // The caller's copy of a value passed by pointer is gone once the caller suspends.
    if (Type *Copied = F.getParamByValType(Index)) {
      AllocaInst *Copy = B.CreateAlloca(Copied, nullptr, "resumable.parameter");
      Copies.push_back({Index, Copy});
      Replacement = Copy;
    }
    F.getArg(Index)->replaceAllUsesWith(Replacement);
  }
  auto *Null = ConstantPointerNull::get(Pointer);
  Result.Identifier = B.CreateIntrinsic(Intrinsic::coro_id, {}, {B.getInt32(0), Null, Null, Null});
  Result.AllocationPoint = cast<Instruction>(Result.Identifier);
  Value *Memory = allocateFrame(B, Result.Delimiter);
  Result.Handle = B.CreateIntrinsic(Intrinsic::coro_begin, {}, {Result.Identifier, Memory});
  B.CreateStore(B.getFalse(), Result.Cancelling);
  for (auto [Index, Copy] : Copies)
    copyValue(B, Copy, Coroutine.getArg(Index + 1), Copy->getAllocatedType());
  B.CreateStore(loadHeader(B, Result.Delimiter, Top), Result.Previous);
  storeHeader(B, Result.Delimiter, Top, Result.Handle);
  B.CreateBr(Body);

  Result.Returning = BasicBlock::Create(C, "resumable.return", &Coroutine);
  Result.Cleanup = BasicBlock::Create(C, "resumable.cleanup", &Coroutine);
  auto *Final = BasicBlock::Create(C, "resumable.final", &Coroutine);
  auto *Trap = BasicBlock::Create(C, "resumable.resumed.after.final", &Coroutine);
  B.SetInsertPoint(Final);
  storeHeader(B, Result.Delimiter, Top, B.CreateLoad(Pointer, Result.Previous));
  storeHeader(B, Result.Delimiter, Finished, Result.Handle);
  suspend(B, Result, true, Trap);
  B.SetInsertPoint(Trap);
  B.CreateIntrinsic(B.getVoidTy(), Intrinsic::trap, {});
  B.CreateUnreachable();

  // A frame destroyed while it is the top, by a cancellation, makes the next one out the
  // top.
  B.SetInsertPoint(Result.Cleanup);
  for (AllocaInst *Arena : reverse(FrameArenas))
    callRuntime(B, "arena_free", B.getVoidTy(), {Arena});
  Value *Current = loadHeader(B, Result.Delimiter, Top);
  Value *Restored = B.CreateSelect(B.CreateICmpEQ(Current, Result.Handle),
                                   B.CreateLoad(Pointer, Result.Previous), Current);
  storeHeader(B, Result.Delimiter, Top, Restored);
  Value *Freed = B.CreateIntrinsic(Intrinsic::coro_free, {}, {Result.Identifier, Result.Handle});
  releaseFrame(B, Result.Delimiter, Freed, Result.Returning);
  B.SetInsertPoint(Result.Returning);
  B.CreateIntrinsic(Intrinsic::coro_end, {},
                    {Result.Handle, B.getFalse(), ConstantTokenNone::get(C)});
  B.CreateRet(Result.Handle);
  rewriteReturns(Result, Blocks, Final);
  return Result;
}

// Suspend at B's position: continue at Resumed when resumed, clean up when destroyed, and
// otherwise return to whoever started or resumed this frame.
void Lowering::suspend(IRBuilder<> &B, const Frame &Frame, bool Final, BasicBlock *Resumed) {
  Value *State = B.CreateIntrinsic(Intrinsic::coro_suspend, {},
                                   {ConstantTokenNone::get(C), B.getInt1(Final)});
  BasicBlock *Destroyed = Frame.Cleanup;
  if (!Final) {
    Destroyed = BasicBlock::Create(C, "resumable.cancelling", Frame.Coroutine);
    IRBuilder<> Cancelling(Destroyed);
    Cancelling.CreateStore(Cancelling.getTrue(), Frame.Cancelling);
    Cancelling.CreateBr(Resumed);
  }
  SwitchInst *Dispatch = B.CreateSwitch(State, Frame.Returning, 2);
  Dispatch->addCase(B.getInt8(0), Resumed);
  Dispatch->addCase(B.getInt8(1), Destroyed);
}

void Lowering::rewriteReturns(const Frame &Frame, ArrayRef<BasicBlock *> Blocks, BasicBlock *Final) {
  for (BasicBlock *Block : Blocks) {
    auto *Return = dyn_cast<ReturnInst>(Block->getTerminator());
    if (!Return)
      continue;
    auto *Returned = BasicBlock::Create(C, "resumable.returned", Frame.Coroutine);
    IRBuilder<> B(Return);
    B.CreateCondBr(B.CreateLoad(B.getInt1Ty(), Frame.Cancelling), Frame.Cleanup, Returned);
    B.SetInsertPoint(Returned);
    if (Value *V = Return->getReturnValue())
      B.CreateStore(V, Frame.Coroutine->getArg(Frame.Coroutine->arg_size() - 1));
    B.CreateBr(Final);
    Return->eraseFromParent();
  }
}

// The value a rewritten call left in Slot becomes the call's value.
static void finishCall(CallInst *Call, AllocaInst *Slot, BasicBlock *Continuation) {
  if (Slot) {
    IRBuilder<> B(&*Continuation->getFirstInsertionPt());
    B.SetCurrentDebugLocation(Call->getDebugLoc());
    Call->replaceAllUsesWith(B.CreateLoad(Slot->getAllocatedType(), Slot));
  }
  Call->eraseFromParent();
}

void Lowering::rewriteResumableCall(CallInst *Call, Value *Coroutine, const Frame &Frame) {
  IRBuilder<> Allocations(Frame.AllocationPoint);
  AllocaInst *Slot = nullptr;
  SmallVector<Value *, 8> Arguments{Frame.Delimiter};
  append_range(Arguments, Call->args());
  if (!Call->getType()->isVoidTy()) {
    Slot = Allocations.CreateAlloca(Call->getType(), nullptr, "resumable.slot");
    Arguments.push_back(Slot);
  }
  IRBuilder<> B(Call);
  Value *Child = B.CreateCall(coroutineEntryType(Call->getFunctionType(), Pointer), Coroutine, Arguments);
  Value *Returned = B.CreateICmpEQ(loadHeader(B, Frame.Delimiter, Finished), Child);
  BasicBlock *Block = Call->getParent();
  BasicBlock *Continuation = splitAfter(Call);
  auto *Synchronous = BasicBlock::Create(C, "resumable.completed", Frame.Coroutine, Continuation);
  auto *Waiting = BasicBlock::Create(C, "resumable.waiting", Frame.Coroutine, Continuation);
  B.SetInsertPoint(Block);
  B.CreateCondBr(Returned, Synchronous, Waiting);
  B.SetInsertPoint(Synchronous);
  storeHeader(B, Frame.Delimiter, Finished, ConstantPointerNull::get(Pointer));
  B.CreateIntrinsic(Intrinsic::coro_destroy, {}, {Child});
  B.CreateBr(Continuation);
  B.SetInsertPoint(Waiting);
  suspend(B, Frame, false, Continuation);
  finishCall(Call, Slot, Continuation);
}

void Lowering::rewriteOperation(CallInst *Call, Function &Suspend, const Frame &Frame) {
  IRBuilder<> Allocations(Frame.AllocationPoint);
  Signature Operation(Suspend);
  StructType *Record = recordType(Suspend);
  AllocaInst *Arguments = Allocations.CreateAlloca(Record, nullptr, "resumable.arguments");
  AllocaInst *Slot = nullptr;
  Value *Reply = ConstantPointerNull::get(Pointer);
  if (Operation.returnsThroughPointer())
    Reply = Call->getArgOperand(0);
  else if (!Suspend.getReturnType()->isVoidTy())
    Reply = Slot = Allocations.CreateAlloca(Suspend.getReturnType(), nullptr, "resumable.reply");
  IRBuilder<> B(Call);
  unsigned First = Operation.firstParameter();
  for (unsigned Index = First; Index < Call->arg_size(); ++Index)
    storeParameter(B, Suspend, Index, Call->getArgOperand(Index),
                   B.CreateStructGEP(Record, Arguments, Index - First));
  storeHeader(B, Frame.Delimiter, ReplySlot, Reply);
  storeHeader(B, Frame.Delimiter, HeaderField::Arguments, Arguments);
  if (Suspend.hasFnAttribute(StoreFact))
    storeHeader(B, Frame.Delimiter, Store,
                B.CreateStructGEP(Record, Arguments, factNumber(Suspend, "store") - First));
  storeHeader(B, Frame.Delimiter, HeaderField::Operation,
              ConstantInt::get(Word, factNumber(Suspend, "operation")));
  BasicBlock *Block = Call->getParent();
  BasicBlock *Continuation = splitAfter(Call);
  B.SetInsertPoint(Block);
  suspend(B, Frame, false, Continuation);
  finishCall(Call, Slot, Continuation);
}

bool Lowering::rewriteCalls(const Frame &Frame) {
  SmallVector<CallInst *, 16> Calls;
  for (BasicBlock &Block : *Frame.Coroutine)
    for (Instruction &I : Block)
      if (isResumableIndirectCall(I)) {
        Calls.push_back(cast<CallInst>(&I));
      } else if (Function *Callee = calledFunction(I)) {
        Role CalleeRole = roleOf(*Callee);
        if (CalleeRole == Role::Resumable || CalleeRole == Role::Suspend || CalleeRole == Role::Cancelled)
          Calls.push_back(cast<CallInst>(&I));
      }
  for (CallInst *Call : Calls) {
    if (isResumableIndirectCall(*Call)) {
      if (!Call->getMetadata(GuardedMetadata))
        return refuse("an indirect resumable call can be cancelled without running its caller's cleanup");
      if (Call->getFunctionType()->isVarArg())
        return refuse("an indirect resumable call cannot use a variadic signature");
      rewriteResumableCall(Call, Call->getCalledOperand(), Frame);
      continue;
    }
    Function &Callee = *Call->getCalledFunction();
    Role CalleeRole = roleOf(Callee);
    if (CalleeRole == Role::Cancelled) {
      IRBuilder<> B(Call);
      Call->replaceAllUsesWith(B.CreateLoad(B.getInt1Ty(), Frame.Cancelling));
      Call->eraseFromParent();
      continue;
    }
    // Without its guard the call could not run the body's cleanup when cancelled.
    if (!Call->getMetadata(GuardedMetadata))
      return refuse("a call of " + Callee.getName() + " can be cancelled without running the cleanup of its caller");
    if (CalleeRole == Role::Suspend)
      rewriteOperation(Call, Callee, Frame);
    else
      rewriteResumableCall(Call, Coroutines.lookup(&Callee), Frame);
  }
  return true;
}

} // namespace elisa::resumable
