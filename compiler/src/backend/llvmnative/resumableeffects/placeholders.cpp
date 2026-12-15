//go:build cgo

// Bodies of the functions generated around a resumable installation. Until here each
// only calls itself. `state` is the delimiter's address.

#include "resumable.h"

#include <llvm/IR/Intrinsics.h>

using namespace llvm;

namespace elisa::resumable {

// Give F an empty body.
static BasicBlock *restart(Function &F) {
  F.setSubprogram(nullptr);
  for (BasicBlock &Block : F)
    Block.dropAllReferences();
  while (!F.empty())
    F.begin()->eraseFromParent();
  return BasicBlock::Create(F.getContext(), "entry", &F);
}

Value *Lowering::stateDelimiter(IRBuilder<> &B, Function &F) {
  return B.CreateIntToPtr(F.getArg(Signature(F).firstParameter()), Pointer);
}

// A packed value is a handle into a store. What Driver hands to a clause comes from the
// suspended operation, so each call takes the store that operation was given, not the one
// of the installing function. The result is read after the last operation and needs none.
bool Lowering::handOnStore(Function &Driver) {
  Argument *Given = Driver.getArg(factNumber(Driver, "store"));
  SmallVector<Use *, 8> Uses;
  for (Use &U : Given->uses())
    Uses.push_back(&U);
  for (Use *U : Uses) {
    if (auto *Call = dyn_cast<CallInst>(U->getUser())) {
      Function *Callee = Call->getCalledFunction();
      if (Callee && roleOf(*Callee) == Role::Result)
        continue;
      IRBuilder<> B(Call);
      U->set(B.CreateLoad(Given->getType(), loadHeader(B, stateDelimiter(B, Driver), Store)));
      continue;
    }
    // The parameter's own variable, which nothing reads.
    auto *Saved = dyn_cast<StoreInst>(U->getUser());
    if (!Saved || !Saved->getPointerOperand()->hasOneUse())
      return refuse(Driver.getName() + " uses the store of packed values outside a call");
  }
  return true;
}

std::optional<DelimiterLayout> Lowering::delimiterLayout(Function &Begin, Function &Root) {
  DelimiterLayout Layout;
  SmallVector<Type *, 24> Fields{Header};
  Layout.Captures = Fields.size();
  Signature BeginSignature(Begin), RootSignature(Root);
  for (unsigned Index = 0, Count = factNumber(Begin, "captures"); Index < Count; ++Index)
    Fields.push_back(BeginSignature.parameterType(Index));
  Type *Absent = Type::getInt8Ty(C);
  Layout.Result = Fields.size();
  Type *Result = RootSignature.resultType();
  Fields.push_back(Result->isVoidTy() ? Absent : Result);
  Layout.Status = Fields.size();
  Fields.push_back(RootSignature.isFallible() ? Root.getReturnType() : Absent);
  Layout.Region = Fields.size();
  Fields.push_back(ArrayType::get(Type::getInt128Ty(C), factNumber(Root, "region.units")));
  Layout.Arena = Fields.size();
  Fields.push_back(ArrayType::get(Type::getInt128Ty(C), FrameArenaUnits));
  for (Type *Field : Fields)
    if (DL.getABITypeAlign(Field).value() > UnitBytes) {
      refuse("a capture or the answer of " + Begin.getName() + " needs an alignment above 16 bytes");
      return std::nullopt;
    }
  Layout.Type = StructType::get(C, Fields);
  return Layout;
}

// The layout of the installation whose `begin` F names.
std::optional<DelimiterLayout> Lowering::installationLayout(Function &F) {
  Function *Begin = factFunction(F, "begin");
  Function *Root = Begin ? factFunction(*Begin, "root") : nullptr;
  if (!Root) {
    refuse(F.getName() + " belongs to no installation");
    return std::nullopt;
  }
  return delimiterLayout(*Begin, *Root);
}

// `begin(captures..., parameters..., [region]) -> state`
bool Lowering::buildBegin(Function &F) {
  Function *Root = factFunction(F, "root");
  Function *Coroutine = Root ? Coroutines.lookup(Root) : nullptr;
  if (!Coroutine)
    return refuse(F.getName() + " names no resumable function");
  std::optional<DelimiterLayout> Layout = delimiterLayout(F, *Root);
  if (!Layout)
    return false;
  Signature RootSignature(*Root);
  unsigned First = RootSignature.firstParameter(), Captures = factNumber(F, "captures");
  if (Root->arg_size() - First != F.arg_size() - Captures)
    return refuse(F.getName() + " and the function it starts need different regions");

  IRBuilder<> B(restart(F));
  const StructLayout *Offsets = DL.getStructLayout(Layout->Type);
  Value *Delimiter = callRuntime(B, "malloc", Pointer, {ConstantInt::get(Size, DL.getTypeAllocSize(Layout->Type))});
  // The arena needs no clearing.
  B.CreateMemSet(Delimiter, B.getInt8(0), Offsets->getElementOffset(Layout->Arena), Align(UnitBytes));
  auto Field = [&](unsigned Index) { return B.CreateStructGEP(Layout->Type, Delimiter, Index); };
  Value *Arena = Field(Layout->Arena);
  storeHeader(B, Delimiter, ArenaTop, Arena);
  storeHeader(B, Delimiter, ArenaEnd, B.CreatePtrAdd(Arena, ConstantInt::get(Size, FrameArenaUnits * UnitBytes)));
  for (unsigned Index = 0; Index < Captures; ++Index)
    storeParameter(B, F, Index, F.getArg(Index), Field(Layout->Captures + Index));
  Value *Result = Field(Layout->Result);
  SmallVector<Value *, 8> Arguments{Delimiter};
  if (First)
    Arguments.push_back(Result);
  std::optional<unsigned> Region = RootSignature.regionParameter();
  for (unsigned Index = First; Index < Root->arg_size(); ++Index) {
    Value *Argument = F.getArg(Captures + Index - First);
    if (Region == Index) {
      storeHeader(B, Delimiter, Answers, Argument);
      Argument = Field(Layout->Region);
      storeHeader(B, Delimiter, ResultRegion, Argument);
      FunctionType *Release = FunctionType::get(B.getVoidTy(), {Pointer}, false);
      storeHeader(B, Delimiter, ReleaseRegion, M.getOrInsertFunction("arena_free", Release).getCallee());
    }
    Arguments.push_back(Argument);
  }
  if (!Root->getReturnType()->isVoidTy())
    Arguments.push_back(RootSignature.isFallible() ? Field(Layout->Status) : Result);
  B.CreateCall(Coroutine, Arguments);
  B.CreateRet(B.CreatePtrToInt(Delimiter, F.getReturnType()));
  return true;
}

// `run(state) -> operation`: resume the top frame until an operation is pending, whose
// number it returns, or no frame is left, when it returns zero.
void Lowering::buildRun(Function &F) {
  IRBuilder<> B(restart(F));
  Value *Delimiter = stateDelimiter(B, F);
  auto Block = [&](const char *Name) { return BasicBlock::Create(C, Name, &F); };
  BasicBlock *Check = Block("check"), *Pending = Block("pending"), *Idle = Block("idle");
  BasicBlock *Completed = Block("completed"), *Resume = Block("resume");
  BasicBlock *ResumeTop = Block("resume.top"), *Done = Block("done");
  Constant *NoOperation = ConstantInt::get(Word, 0);
  B.CreateBr(Check);
  B.SetInsertPoint(Check);
  Value *Number = loadHeader(B, Delimiter, Operation);
  B.CreateCondBr(B.CreateICmpNE(Number, NoOperation), Pending, Idle);
  B.SetInsertPoint(Pending);
  storeHeader(B, Delimiter, Operation, NoOperation);
  B.CreateRet(Number);
  B.SetInsertPoint(Idle);
  Value *Returned = loadHeader(B, Delimiter, Finished);
  B.CreateCondBr(B.CreateIsNotNull(Returned), Completed, Resume);
  B.SetInsertPoint(Completed);
  storeHeader(B, Delimiter, Finished, ConstantPointerNull::get(Pointer));
  B.CreateIntrinsic(Intrinsic::coro_destroy, {}, {Returned});
  B.CreateBr(Resume);
  B.SetInsertPoint(Resume);
  Value *Innermost = loadHeader(B, Delimiter, Top);
  B.CreateCondBr(B.CreateIsNull(Innermost), Done, ResumeTop);
  B.SetInsertPoint(ResumeTop);
  B.CreateIntrinsic(Intrinsic::coro_resume, {}, {Innermost});
  B.CreateBr(Check);
  B.SetInsertPoint(Done);
  B.CreateRet(NoOperation);
}

// `cancel(state)`: destroy the frames from the top, then free the region of a result
// nobody takes and the delimiter.
void Lowering::buildCancel(Function &F) {
  IRBuilder<> B(restart(F));
  Value *Delimiter = stateDelimiter(B, F);
  auto Block = [&](const char *Name) { return BasicBlock::Create(C, Name, &F); };
  BasicBlock *Unwind = Block("unwind"), *Destroy = Block("destroy"), *Unwound = Block("unwound");
  BasicBlock *Release = Block("release.region"), *Done = Block("done");
  B.CreateBr(Unwind);
  B.SetInsertPoint(Unwind);
  Value *Innermost = loadHeader(B, Delimiter, Top);
  B.CreateCondBr(B.CreateIsNull(Innermost), Unwound, Destroy);
  B.SetInsertPoint(Destroy);
  B.CreateIntrinsic(Intrinsic::coro_destroy, {}, {Innermost});
  B.CreateBr(Unwind);
  B.SetInsertPoint(Unwound);
  Value *Region = loadHeader(B, Delimiter, ResultRegion);
  B.CreateCondBr(B.CreateIsNull(Region), Done, Release);
  B.SetInsertPoint(Release);
  B.CreateCall(FunctionType::get(B.getVoidTy(), {Pointer}, false), loadHeader(B, Delimiter, ReleaseRegion), {Region});
  B.CreateBr(Done);
  B.SetInsertPoint(Done);
  callRuntime(B, "free", B.getVoidTy(), {Delimiter});
  B.CreateRetVoid();
}

// Return the value at Field the way F returns its value.
void Lowering::returnField(IRBuilder<> &B, Function &F, Value *Field) {
  if (Signature(F).returnsThroughPointer()) {
    copyValue(B, F.getArg(0), Field, Signature(F).resultType());
    B.CreateRetVoid();
  } else {
    B.CreateRet(B.CreateLoad(F.getReturnType(), Field));
  }
}

// `capture(state) -> Capture`
bool Lowering::buildCapture(Function &F) {
  std::optional<DelimiterLayout> Layout = installationLayout(F);
  if (!Layout)
    return false;
  IRBuilder<> B(restart(F));
  returnField(B, F, B.CreateStructGEP(Layout->Type, stateDelimiter(B, F), Layout->Captures + factNumber(F, "index")));
  return true;
}

// `argument(state) -> Argument` of the suspended operation
bool Lowering::buildArgument(Function &F) {
  Function *Suspend = factFunction(F, "suspend");
  if (!Suspend)
    return refuse(F.getName() + " belongs to no operation");
  IRBuilder<> B(restart(F));
  Value *Record = loadHeader(B, stateDelimiter(B, F), Arguments);
  returnField(B, F, B.CreateStructGEP(recordType(*Suspend), Record, factNumber(F, "index")));
  return true;
}

// `reads(state) -> region` of the suspended operation
bool Lowering::buildReads(Function &F) {
  Function *Suspend = factFunction(F, "suspend");
  if (!Suspend)
    return refuse(F.getName() + " belongs to no operation");
  Signature Operation(*Suspend);
  std::optional<unsigned> Region = Operation.regionParameter();
  if (!Region)
    return refuse(Suspend->getName() + " is told no region for its reply");
  IRBuilder<> B(restart(F));
  Value *Record = loadHeader(B, stateDelimiter(B, F), Arguments);
  returnField(B, F, B.CreateStructGEP(recordType(*Suspend), Record, *Region - Operation.firstParameter()));
  return true;
}

// `answers(state, region)`
bool Lowering::buildAnswers(Function &F) {
  std::optional<unsigned> Region = Signature(F).regionParameter();
  if (!Region)
    return refuse(F.getName() + " is told no region");
  IRBuilder<> B(restart(F));
  storeHeader(B, stateDelimiter(B, F), Answers, F.getArg(*Region));
  B.CreateRetVoid();
  return true;
}

// `result(state, [region]) -> Answer`: the root's value. Its region joins the caller's, and
// the delimiter is freed.
bool Lowering::buildResult(Function &F) {
  std::optional<DelimiterLayout> Layout = installationLayout(F);
  if (!Layout)
    return false;
  Signature Result(F);
  IRBuilder<> B(restart(F));
  Value *Delimiter = stateDelimiter(B, F);
  Value *Field = B.CreateStructGEP(Layout->Type, Delimiter, Layout->Result);
  if (Result.returnsThroughPointer())
    copyValue(B, F.getArg(0), Field, Result.resultType());
  if (Result.isFallible())
    Field = B.CreateStructGEP(Layout->Type, Delimiter, Layout->Status);
  Value *Returned = F.getReturnType()->isVoidTy() ? nullptr : B.CreateLoad(F.getReturnType(), Field);
  if (std::optional<unsigned> Region = Result.regionParameter())
    callRuntime(B, "arena_adopt", B.getVoidTy(),
                {F.getArg(*Region), B.CreateStructGEP(Layout->Type, Delimiter, Layout->Region)});
  callRuntime(B, "free", B.getVoidTy(), {Delimiter});
  Returned ? B.CreateRet(Returned) : B.CreateRetVoid();
  return true;
}

// `reply(state, [reply])`
void Lowering::buildReply(Function &F) {
  IRBuilder<> B(restart(F));
  if (F.arg_size() > 1 && !factNumber(F, "discards"))
    storeParameter(B, F, 1, F.getArg(1), loadHeader(B, stateDelimiter(B, F), ReplySlot));
  B.CreateRetVoid();
}

bool Lowering::buildPlaceholder(Function &F, Role FunctionRole) {
  switch (FunctionRole) {
  case Role::Begin:
    return buildBegin(F);
  case Role::Run:
    buildRun(F);
    return true;
  case Role::Capture:
    return buildCapture(F);
  case Role::Argument:
    return buildArgument(F);
  case Role::Reads:
    return buildReads(F);
  case Role::Answers:
    return buildAnswers(F);
  case Role::Reply:
    buildReply(F);
    return true;
  case Role::Result:
    return buildResult(F);
  case Role::Region: {
    IRBuilder<> B(restart(F));
    B.CreateRet(loadHeader(B, stateDelimiter(B, F), Answers));
    return true;
  }
  case Role::Cancel:
    buildCancel(F);
    return true;
  case Role::Undriven: {
    // A computation that can fail is only continued by its installation's own driver.
    IRBuilder<> B(restart(F));
    B.CreateIntrinsic(B.getVoidTy(), Intrinsic::trap, {});
    B.CreateUnreachable();
    return true;
  }
  default:
    return true;
  }
}

} // namespace elisa::resumable
