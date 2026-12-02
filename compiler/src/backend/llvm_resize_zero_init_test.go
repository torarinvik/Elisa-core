//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// Deep audit #9: `da.resize(n)` advances the live count without writing the new slots.
// The bump allocator never zeroes, so for element types whose uninitialized bytes are
// unsafe to observe as a valid value (references, handles, nested dynamic containers),
// the grown tail must be zero-filled — otherwise a read-before-write sees recycled heap
// garbage as a wild pointer/handle (a no-Unsafe-needed memory-safety hole).
func TestGenerateLLVMIRResizeZeroFillsContainerElementTail(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_resize_zero_fill_container.elisa", `
def kernel() -> usize:
	xs: mutable darray[view[u8]] = []
	_ = xs.resize(8.usize())
	return xs.count
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	if !strings.Contains(output, "darray.resize.zerofill") {
		t.Fatalf("expected resize of a container-element darray to zero-fill the grown tail, got:\n%s", output)
	}
}

// A resize the program writes zeroes the elements it adds whatever their type, so a
// shrink followed by a grow never brings dropped numbers back.
func TestGenerateLLVMIRResizeZeroFillsScalarElementTail(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_resize_zero_fill_scalar.elisa", `
def kernel() -> usize:
	xs: mutable darray[i64] = []
	_ = xs.resize(8.usize())
	return xs.count
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	if !strings.Contains(output, "darray.resize.zerofill") {
		t.Fatalf("expected resize of a scalar-element darray to zero-fill the grown tail, got:\n%s", output)
	}
}

// A comprehension's own resize of scalar elements skips the fill: its loop writes
// every element it adds before anything reads one.
func TestGenerateLLVMIRComprehensionResizeSkipsZeroFillForScalarElements(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_comprehension_resize_no_zero_fill.elisa", `
def kernel(count: usize) -> usize:
	xs: darray[i64] = [index.i64() for index in 0..<count]
	return xs.count
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	if !strings.Contains(output, "darray.resize") {
		t.Fatalf("expected the comprehension to lower through resize, got:\n%s", output)
	}
	if strings.Contains(output, "darray.resize.zerofill") {
		t.Fatalf("expected the comprehension's resize to skip the zero-fill, got:\n%s", output)
	}
}

// libc memset takes C int, not pointer-sized Elisa int. A source declaration
// must agree with the synthesized call used to initialize a grown container.
func TestGenerateLLVMIRResizeMemsetMatchesCIntDeclaration(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_memset_c_int.elisa", `
extern memset(dest: mutable void&, value: i32, count: usize) -> mutable void&
def kernel() -> usize:
 xs: mutable darray[view[u8]] = []
 _ = xs.resize(8.usize())
 return xs.count
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "@memset(ptr") || !strings.Contains(output, "i32 0") {
		t.Fatalf("missing C-int memset call:\n%s", output)
	}
}

func TestGenerateLLVMIRStringMemcmpMatchesCIntDeclaration(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_memcmp_c_int.elisa", `
extern memcmp(left: void&, right: void&, count: usize) -> i32
def kernel(value: sview) -> bool:
 return value == "long enough for memcmp"
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "call i32 @memcmp(") {
		t.Fatalf("missing C-int memcmp call:\n%s", output)
	}
}

func TestGenerateLLVMIRZeroedMemsetMatchesCIntDeclaration(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_zeroed_memset_c_int.elisa", `
extern memset(dest: mutable void&, value: i32, count: usize) -> mutable void&
struct Large:
 a: i64[32]
def kernel() -> Large:
 value: Large = zeroed
 return value
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "@memset(ptr") || !strings.Contains(output, "i32 0") {
		t.Fatalf("missing C-int zeroed memset call:\n%s", output)
	}
}
