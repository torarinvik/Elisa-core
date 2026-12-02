//go:build cgo

package backend

import "testing"

// A read of a global array at a constant index addresses it with a constant
// expression. LLVM keeps one constant per set of operands and flags, so the in-bounds
// address must be built in bounds: marking a folded address afterwards left it filed
// under its old flags, and disposing the module then wrote past LLVM's constant table.
func TestLLVMConstantIndexAddressIsTheUniquedInBoundsConstant(t *testing.T) {
	const source = `global xs: i64[3] = [10, 20, 30]

def main() -> i64:
    return xs[1]
`
	result := parseAndAnalyzeBackendTest(t, "constant_index_address.elisa", source)
	g, err := compileLLVMModuleConfigured(result, OptimizationLevel0, DefaultPackedLoweringProfile(), "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer g.dispose()
	main := llvmGetNamedFunction(g.module, cStringFree("main"))
	if main == nil {
		t.Fatal("no main function")
	}
	found := 0
	for block := llvmGetEntryBasicBlock(main); block != nil; block = llvmGetNextBasicBlock(block) {
		for instruction := llvmGetFirstInstruction(block); instruction != nil; instruction = llvmGetNextInstruction(instruction) {
			if llvmIsALoadInst(instruction) == nil {
				continue
			}
			address := llvmGetOperand(instruction, 0)
			if llvmIsAConstantExpr(address) == nil {
				continue
			}
			found++
			indices := []llvmIRValueRef{llvmGetOperand(address, 1), llvmGetOperand(address, 2)}
			uniqued := llvmConstInBoundsGEP2(llvmGetGEPSourceElementType(address), llvmGetOperand(address, 0), llvmValueSlicePtr(indices), llvmIRUnsigned(len(indices)))
			if uniqued != address {
				t.Fatal("the constant address is not the uniqued in-bounds constant: its flags changed after LLVM filed it")
			}
		}
	}
	if found != 1 {
		t.Fatalf("got %d loads through a constant address, want 1", found)
	}
}
