// The resumable effect lowering: functions marked `elisa.effect` = `resumable` become
// coroutines, and the placeholders generated around an installation get their bodies.
//
// An installation's computation runs on a delimiter, one heap block:
//
//   {header, captures..., result, status, region, arena}
//
// The header is the same for every installation. `result` and `status` receive what the
// root returns, `region` is the region its result is built in, and `arena` holds the
// coroutine frames, which are released in the reverse of the order they are made in.
#pragma once

#include <llvm/ADT/DenseMap.h>
#include <llvm/ADT/SmallVector.h>
#include <llvm/ADT/StringRef.h>
#include <llvm/IR/IRBuilder.h>
#include <llvm/IR/InstrTypes.h>
#include <llvm/IR/Module.h>
#include <optional>

namespace elisa::resumable {

enum class Role {
  None,
  Resumable, // a function that can be suspended
  Suspend,   // an operation called by one
  Cancelled, // asks whether the calling frame is being cancelled
  Begin,
  Run,
  Capture,
  Argument,
  Reads,   // the region a suspended operation is called in, where its reply goes
  Answers, // makes the caller's region the one the installation answers in
  Reply,
  Result,
  Region,
  Cancel,
  Undriven,
  Dispatches, // the driver of an installation, an ordinary function
  Unused,
};

Role roleOf(const llvm::Function &F);
// The number in F's fact Key, or zero.
unsigned factNumber(const llvm::Function &F, llvm::StringRef Key);
// The function that F's fact Key names, or null.
llvm::Function *factFunction(const llvm::Function &F, llvm::StringRef Key);

// The function a call names directly, or null.
llvm::Function *calledFunction(const llvm::Instruction &I);

// Move what follows Call into a new block and return it. Call's block is left without a
// terminator.
llvm::BasicBlock *splitAfter(llvm::CallInst *Call);

constexpr llvm::StringLiteral GuardedMetadata = "elisa.cancellation.guarded";
// The called operand is a coroutine entry with the ordinary call's argument
// and result types extended by the delimiter and result slot.
constexpr llvm::StringLiteral IndirectMetadata = "elisa.resumable.indirect";
// A method table may refer to the coroutine ABI before the pass creates its body.
constexpr llvm::StringLiteral EntryDeclaration = "elisa.resumable.entry";
constexpr llvm::StringLiteral FrameArenaMetadata = "elisa.resumable.frame_arena";

inline bool isResumableIndirectCall(const llvm::Instruction &Instruction) {
  const auto *Call = llvm::dyn_cast<llvm::CallInst>(&Instruction);
  return Call && !Call->getCalledFunction() && Call->getMetadata(IndirectMetadata);
}
// Which parameter of an operation or a driver is the store of the packed values it carries.
constexpr llvm::StringLiteral StoreFact = "elisa.effect.store";
constexpr llvm::StringLiteral CancelledName = "__elisa_resumable_cancelled";

constexpr uint64_t FrameArenaUnits = 1024;
constexpr uint64_t UnitBytes = 16;

enum HeaderField : unsigned {
  ReplySlot,     // where the suspended operation reads its reply
  Arguments,     // the record of the suspended operation's arguments
  Operation,     // the suspended operation's number, zero when none is
  Top,           // the innermost live frame
  Finished,      // a frame that returned and is not yet destroyed
  ArenaTop,
  ArenaEnd,
  Answers,       // the region the installation's answers live in
  ResultRegion,  // the region the root's result is built in, or null
  ReleaseRegion, // how to free it
  Store,         // where the suspended operation keeps the store of its packed values
  HeaderFieldCount,
};

// How a function passes its values.
struct Signature {
  llvm::Function &F;
  explicit Signature(llvm::Function &F) : F(F) {}

  // A function that can fail returns its status, and its value through its first
  // parameter. That value takes exactly `value.units` units of `value.unit` bytes, where a
  // unit is as aligned as the value: the caller's storage for it is no larger.
  bool isFallible() const;
  bool returnsThroughPointer() const;
  unsigned firstParameter() const { return returnsThroughPointer() ? 1 : 0; }
  // The type that holds the value F returns, whichever way it returns it.
  llvm::Type *resultType() const;
  // The type of parameter Index's value, which may be passed by pointer.
  llvm::Type *parameterType(unsigned Index) const;
  // The parameter that receives the caller's region, if any.
  std::optional<unsigned> regionParameter() const;
};

struct DelimiterLayout {
  llvm::StructType *Type;
  unsigned Captures, Result, Status, Region, Arena;
};

class Lowering {
public:
  explicit Lowering(llvm::Module &M);
  // Lowers the whole module and returns how many functions were replaced. When it cannot,
  // Refusal says why.
  unsigned run();
  std::string Refusal;

private:
  // The pieces every rewrite inside one coroutine refers to.
  struct Frame {
    llvm::Function *Coroutine;
    llvm::Argument *Delimiter;
    llvm::Value *Identifier, *Handle;
    llvm::AllocaInst *Cancelling, *Previous;
    llvm::Instruction *AllocationPoint;
    llvm::BasicBlock *Cleanup, *Returning;
  };

  bool refuse(const llvm::Twine &Reason);

  // frames.cpp
  llvm::Function *declareCoroutine(llvm::Function &F);
  Frame buildFrame(llvm::Function &F, llvm::Function &Coroutine);
  llvm::Value *allocateFrame(llvm::IRBuilder<> &B, llvm::Value *Delimiter);
  void releaseFrame(llvm::IRBuilder<> &B, llvm::Value *Delimiter, llvm::Value *Memory,
                    llvm::BasicBlock *After);
  void suspend(llvm::IRBuilder<> &B, const Frame &Frame, bool Final, llvm::BasicBlock *Resumed);
  void rewriteReturns(const Frame &Frame, llvm::ArrayRef<llvm::BasicBlock *> Blocks,
                      llvm::BasicBlock *Final);
  bool rewriteCalls(const Frame &Frame);
  bool handOnStore(llvm::Function &Driver);
  void rewriteResumableCall(llvm::CallInst *Call, llvm::Value *Coroutine, const Frame &Frame);
  void rewriteOperation(llvm::CallInst *Call, llvm::Function &Suspend, const Frame &Frame);

  // placeholders.cpp
  bool buildPlaceholder(llvm::Function &F, Role FunctionRole);
  bool buildBegin(llvm::Function &F);
  void buildRun(llvm::Function &F);
  void buildCancel(llvm::Function &F);
  bool buildCapture(llvm::Function &F);
  bool buildArgument(llvm::Function &F);
  bool buildReads(llvm::Function &F);
  bool buildAnswers(llvm::Function &F);
  bool buildResult(llvm::Function &F);
  void buildReply(llvm::Function &F);
  llvm::Value *stateDelimiter(llvm::IRBuilder<> &B, llvm::Function &F);
  void returnField(llvm::IRBuilder<> &B, llvm::Function &F, llvm::Value *Field);
  std::optional<DelimiterLayout> delimiterLayout(llvm::Function &Begin, llvm::Function &Root);
  std::optional<DelimiterLayout> installationLayout(llvm::Function &F);

  // Shared.
  llvm::StructType *recordType(llvm::Function &Suspend);
  llvm::Value *headerField(llvm::IRBuilder<> &B, llvm::Value *Delimiter, HeaderField Field);
  llvm::Type *headerFieldType(HeaderField Field);
  llvm::Value *loadHeader(llvm::IRBuilder<> &B, llvm::Value *Delimiter, HeaderField Field);
  void storeHeader(llvm::IRBuilder<> &B, llvm::Value *Delimiter, HeaderField Field, llvm::Value *V);
  void storeParameter(llvm::IRBuilder<> &B, llvm::Function &F, unsigned Index, llvm::Value *V,
                      llvm::Value *Destination);
  void copyValue(llvm::IRBuilder<> &B, llvm::Value *Destination, llvm::Value *Source,
                 llvm::Type *T);
  llvm::CallInst *callRuntime(llvm::IRBuilder<> &B, llvm::StringRef Name, llvm::Type *Result,
                              llvm::ArrayRef<llvm::Value *> Arguments);

  llvm::Module &M;
  llvm::LLVMContext &C;
  const llvm::DataLayout &DL;
  llvm::PointerType *Pointer;
  llvm::IntegerType *Word, *Size;
  llvm::StructType *Header;
  llvm::DenseMap<llvm::Function *, llvm::Function *> Coroutines;
};

} // namespace elisa::resumable
