//go:build cgo
#include <llvm-c/Transforms/PassBuilder.h>
#include <llvm/Analysis/TargetTransformInfo.h>
#include <llvm/IR/Module.h>
#include <llvm/Support/CBindingWrapping.h>
#include <llvm/Target/TargetMachine.h>

// Gives Options the alias analyses Analyses, LLVM's default ones and scev-aa.
// LLVM's scev-aa aborts on an access whose size is a multiple of vscale, so a
// target whose loops may become scalable vectors (SVE, RISC-V V) keeps the
// default. Options refers to the text of Analyses instead of copying it.
extern "C" void elisacoreSetAliasAnalyses(LLVMPassBuilderOptionsRef Options, LLVMModuleRef Module,
                                          LLVMTargetMachineRef Machine, const char *Analyses) {
  auto *Target = reinterpret_cast<llvm::TargetMachine *>(Machine);
  if (Target && Module)
    for (const llvm::Function &F : *llvm::unwrap(Module))
      if (!F.isDeclaration() && Target->getTargetTransformInfo(F).supportsScalableVectors()) return;
  LLVMPassBuilderOptionsSetAAPipeline(Options, Analyses);
}
