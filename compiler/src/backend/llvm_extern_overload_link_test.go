//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// Native extern overloads use a source-level mangled name to select the Elisa
// signature, but both declarations still name one C symbol. The linker spelling
// must survive the source mangle, otherwise a call through the second overload
// becomes an undefined `__ovl__...` import.
func TestGenerateLLVMIRPreservesNativeExternOverloadLinkName(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "native_extern_overload_link.elisa", `
extern bridge(value: u8&) -> int
extern bridge(value: cstr) -> int

def main() -> int:
    trusted Unsafe.RawExtern:
        return bridge("PATH")
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected native extern overload fixture to analyze, got:\n%s", strings.Join(errs, "\n"))
	}
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	if !strings.Contains(output, "@bridge") {
		t.Fatalf("expected native C symbol declaration/call, got:\n%s", output)
	}
	if strings.Contains(output, "@__ovl__bridge__") {
		t.Fatalf("expected source overload spelling not to leak into native linker symbol, got:\n%s", output)
	}
}

// Two overloads of one C symbol may lower to different LLVM function types, a pointer
// parameter and an integer one. C allows two prototypes of one function: the symbol is
// declared once, and each call passes its own function type instead of the generator
// refusing the second declaration.
func TestGenerateLLVMIRCallsOneNativeSymbolThroughTwoSignatures(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "native_extern_two_signatures.elisa", `
extern malloc(size: usize) -> heap void&? can[Memory.Allocate]
extern free(ptr: heap void&) can[Memory.Release]
extern free(address: uintptr) -> void

def main() -> i32 can[Memory.Allocate, Memory.Release]:
    first: heap void&? = malloc(16.usize())
    if first is block:
        free(block)
    second: heap void&? = malloc(16.usize())
    if second is other:
        trusted Unsafe.PointerCast:
            free(other.cast[uintptr])
    0
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected two signatures of one extern symbol to analyze, got:\n%s", strings.Join(errs, "\n"))
	}
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	if count := strings.Count(output, "declare void @free("); count != 1 {
		t.Fatalf("expected one declaration of @free, got %d:\n%s", count, output)
	}
	if !strings.Contains(output, "call void @free(ptr ") || !strings.Contains(output, "call void @free(i64 ") {
		t.Fatalf("expected one call through each signature, got:\n%s", output)
	}
}
