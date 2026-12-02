// The AArch64 trap that llvm_trap_exit_edges.cpp puts in place of `llvm.trap`:
// one instruction with no operands, constraints or symbol references. Each
// wrapper that includes this file gets its own copy inside its namespace.
#include <llvm/IR/InlineAsm.h>
#include <llvm/IR/InstrTypes.h>
namespace ElisaTrapAsm {
static constexpr const char *Text = "brk #0x1";

// Whether CALL runs that trap and nothing else, so it reaches no definition.
[[maybe_unused]] static bool isTrap(const llvm::CallBase &Call) {
  const auto *Asm = llvm::dyn_cast<llvm::InlineAsm>(Call.getCalledOperand());
  return Asm && Asm->getAsmString() == Text && Asm->getConstraintString().empty() &&
         Call.arg_empty();
}
} // namespace ElisaTrapAsm
