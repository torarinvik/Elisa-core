package backend_test

import (
	"elisacore/src/backend"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateLLVMIRAcceptsShapeErasingDArrayShorthand(t *testing.T) {
	src := `def keep(values: darray[i32]) -> darray[i32]:
    return values

def erase(values: darray[i32, row]) -> darray[i32]:
    return values
`
	result := parseAndAnalyze(t, "backend_darray_shorthand.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"%DynArray__i32 = type { ptr, i64, i64 }",
		"define %DynArray__i32 @keep(%DynArray__i32",
		"define %DynArray__i32 @erase(%DynArray__i32",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestWriteLLVMBitcodeFile(t *testing.T) {
	src := `def increment(value: i32) -> i32:
    return value + 1
`
	result := parseAndAnalyze(t, "backend_bitcode.elisa", src)
	outputPath := filepath.Join(t.TempDir(), "module.bc")

	if err := backend.WriteLLVMBitcodeFile(result, outputPath); err != nil {
		t.Fatalf("WriteLLVMBitcodeFile returned error: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("expected bitcode file to exist: %v", err)
	}
	if len(data) < 4 {
		t.Fatalf("expected non-empty bitcode output, got %d bytes", len(data))
	}
	if !looksLikeBitcodeFile(data) {
		t.Fatalf("expected bitcode magic prefix, got % x", data[:min(len(data), 4)])
	}
}
func TestWriteLLVMObjectFile(t *testing.T) {
	src := `def increment(value: i32) -> i32:
    return value + 1
`
	result := parseAndAnalyze(t, "backend_object.elisa", src)
	outputPath := filepath.Join(t.TempDir(), "module.o")

	if err := backend.WriteLLVMObjectFile(result, outputPath); err != nil {
		t.Fatalf("WriteLLVMObjectFile returned error: %v", err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("expected object file to exist: %v", err)
	}
	if len(data) < 4 {
		t.Fatalf("expected non-empty object output, got %d bytes", len(data))
	}
	if !looksLikeObjectFile(data) {
		t.Fatalf("expected native object file magic, got % x", data[:min(len(data), 4)])
	}
}
func TestGenerateLLVMIRUsesABISizeofForPaddedStructs(t *testing.T) {
	src := `struct Padded:
    tag: i8
    value: i32

def padded_size() -> usize:
    return size_of(Padded)

def array_view_size() -> usize:
	return size_of(view[i32])
`
	result := parseAndAnalyze(t, "backend_sizeof.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"target datalayout =",
		"target triple =",
		"define i64 @padded_size()",
		"ret i64 8",
		"define i64 @array_view_size()",
		"ret i64 16",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestGenerateLLVMIRLowersModuloAndModuloAssign(t *testing.T) {
	src := `global folded_mod: i32 = 20 % 6

def rem_signed(left: i32, right: i32) -> i32:
    return left % right

def rem_unsigned() -> u32:
	value: mutable u32 = 10
	value %= 4
    return value
`
	result := parseAndAnalyze(t, "backend_modulo.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"@folded_mod = global i32 2",
		"define i32 @rem_signed(i32",
		"srem i32",
		"define i32 @rem_unsigned()",
		"urem i32",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
	if strings.Count(output, "urem i32") < 1 {
		t.Fatalf("expected modulo assignment to lower via urem, got:\n%s", output)
	}
}
func TestGenerateLLVMIRLowersPointerArithmetic(t *testing.T) {
	src := `def advance(ptr: u8&, offset: usize) -> u8&:
    return ptr + offset

def advance_commutative(offset: usize, ptr: u8&) -> u8&:
    return offset + ptr

def rewind(ptr: u8&, offset: usize) -> u8&:
    return ptr - offset
`
	result := parseAndAnalyze(t, "backend_pointer_arithmetic.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"define ptr @advance(ptr",
		"define ptr @advance_commutative(i64",
		"define ptr @rewind(ptr",
		"getelementptr i8, ptr",
		"sub i64 0,",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
	if strings.Count(output, "getelementptr i8, ptr") < 3 {
		t.Fatalf("expected pointer arithmetic to lower via GEP in all functions, got:\n%s", output)
	}
}
func TestGenerateLLVMIRLowersManualRegions(t *testing.T) {
	src := `def region_value(seed: i32) -> i32:
	region scratch(1024)
	value: i32& = new[scratch] seed + 1
	return value[0]
`
	result := parseAndAnalyze(t, "backend_manual_regions.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"%Arena = type { ptr, ptr, i64, i64 }",
		"declare ptr @new_region_backend(i64, i64)",
		"declare ptr @arena_alloc(ptr, i64)",
		"declare void @arena_free(ptr)",
		// Every region lowers through the strategy-dispatching allocator; a plain
		// region passes ARENA_STRATEGY_CHAINED (0), which new_region_backend routes to new_region.
		"call ptr @new_region_backend(i64 1024, i64 0)",
		"call ptr @arena_alloc(ptr",
		"call void @arena_free(ptr",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestGenerateLLVMIRLowersRegionCheckpoints(t *testing.T) {
	src := `def region_value(seed: i32) -> i32:
	value: mutable i32 = 0
	region scratch(1024):
		temp: i32& = new[scratch] seed + 1
		value <- temp[0]
	region reused(1024):
		reused_value: i32& = new[reused] seed + 2
		value <- value + reused_value[0]
	return value
`
	result := parseAndAnalyze(t, "backend_region_checkpoints.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"declare ptr @new_region_backend(i64, i64)",
		"call ptr @new_region_backend(i64 1024, i64 0)",
		"call void @arena_free(ptr",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestGenerateLLVMIRLowersNestedRegionCheckpoints(t *testing.T) {
	src := `def region_value(seed: i32) -> i32:
	kept: mutable i32 = 0
	region scratch(1024):
		stable: i32& = new[scratch] seed + 1
		kept <- stable[0]
		region inner(1024):
			temp: i32& = new[inner] seed + 2
			kept <- kept + temp[0]
	return kept
`
	result := parseAndAnalyze(t, "backend_nested_region_checkpoints.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	if got := strings.Count(output, "call ptr @new_region_backend(i64 1024, i64 0)"); got != 2 {
		t.Fatalf("expected 2 scoped region allocations, got %d\n%s", got, output)
	}
	// Scoped regions are released by their lexical-scope cleanup. They are marked
	// non-function-owned at registration time, so the function-exit cleanup must
	// not emit a duplicate free for the same arena.
	if got := strings.Count(output, "call void @arena_free(ptr"); got != 2 {
		t.Fatalf("expected one lexical-scope free per region, got %d\n%s", got, output)
	}
}
func TestGenerateLLVMIRLowersEnumConstructorsAndMatch(t *testing.T) {
	src := `enum MaybeInt:
	None
	Some(int)
	Pair(int, int)

def make_pair() -> MaybeInt:
	return MaybeInt.Pair(3, 4)

def unwrap_or(value: MaybeInt, fallback: int) -> int:
	match value:
		MaybeInt.None:
			return fallback
		MaybeInt.Some(inner):
			return inner
		MaybeInt.Pair(left, right):
			return left + right
	return fallback
`
	result := parseAndAnalyze(t, "backend_enum_match.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"%MaybeInt = type { i32, [2 x i64] }",
		"define %MaybeInt @make_pair()",
		"define i64 @unwrap_or(%MaybeInt",
		"switch i32 %match.tag.value",
		"store i32 2",
		"extractvalue { i64, i64 }",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestGenerateLLVMIRLowersMatchStatementsWithEnumPayloads(t *testing.T) {
	src := `enum MaybeInt:
	None
	Some(int)
	Pair(int, int)

def unwrap_or(value: MaybeInt, fallback: int) -> int:
	match value:
		MaybeInt.None:
			return fallback
		MaybeInt.Some(inner):
			return inner
		MaybeInt.Pair(left, right):
			return left + right
	return fallback
`
	result := parseAndAnalyze(t, "backend_enum_match_stmt_payloads.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"%MaybeInt = type { i32, [2 x i64] }",
		"define i64 @unwrap_or(%MaybeInt",
		"switch i32 %match.tag.value",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
}
func TestGenerateLLVMIRLowersStringMatchStatementsWithTinyLiteralFastPath(t *testing.T) {
	src := `extern next_view() -> StringView

def classify(text: StringView) -> int:
	match text:
		"if":
			return 1
		"local":
			return 2
		_:
			return 0
	return 0

def classify_call() -> int:
	match next_view():
		"if":
			return 1
		_:
			return 0
`
	result := parseAndAnalyze(t, "backend_string_match_stmt_fast_path.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	body := functionIR(output, "classify")
	if body == "" {
		t.Fatalf("expected to find classify body, got:\n%s", output)
	}
	checks := []string{
		"define i64 @classify(%StringView",
		"extractvalue %StringView",
		"load i8, ptr",
		"getelementptr i8, ptr",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
	for _, bad := range []string{"ctx_string_view_eq", "ctx_string_views_eq", "@memcmp("} {
		if strings.Contains(body, bad) {
			t.Fatalf("expected tiny string match literals to avoid %q, got:\n%s", bad, body)
		}
	}
	// The two-byte arm compares one i16 chunk. Longer literals may use
	// wider chunks followed by an i8 tail.
	if strings.Count(body, "= icmp eq i64 %svlit.len") < 2 || !strings.Contains(body, "icmp eq i16") || !strings.Contains(body, "icmp eq i8") {
		t.Fatalf("expected direct chunk comparisons for both string arms, got:\n%s", body)
	}
	callBody := functionIR(output, "classify_call")
	if strings.Count(callBody, "call %StringView @next_view(") != 1 {
		t.Fatalf("expected the effectful match scrutinee to be evaluated exactly once, got:\n%s", callBody)
	}
	if strings.Contains(callBody, "ctx_string_views_eq") {
		t.Fatalf("expected the already-evaluated view to use the literal fast path, got:\n%s", callBody)
	}
}
func TestGenerateLLVMIRLowersStringMatchStatementsWithoutPhi(t *testing.T) {
	src := `def classify(text: StringView) -> int:
	match text:
		"do":
			return 1
		"end":
			return 2
		_:
			return 0
`
	result := parseAndAnalyze(t, "backend_string_match_stmt.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	body := functionIR(output, "classify")
	if body == "" {
		t.Fatalf("expected to find classify body, got:\n%s", output)
	}
	checks := []string{
		"define i64 @classify(%StringView",
		"extractvalue %StringView",
		"load i8, ptr",
		"getelementptr i8, ptr",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
	for _, bad := range []string{"phi i64", "ctx_string_view_eq", "ctx_string_views_eq", "@memcmp("} {
		if strings.Contains(body, bad) {
			t.Fatalf("expected statement-form tiny string match to avoid %q, got:\n%s", bad, body)
		}
	}
	// The two-byte arm compares one i16 chunk. Longer literals may use
	// wider chunks followed by an i8 tail.
	if strings.Count(body, "= icmp eq i64 %svlit.len") < 2 || !strings.Contains(body, "icmp eq i16") || !strings.Contains(body, "icmp eq i8") {
		t.Fatalf("expected direct chunk comparisons for both string arms, got:\n%s", body)
	}
}
func TestGenerateLLVMIRLowersNestedMatchPatterns(t *testing.T) {
	src := `enum Inner:
	A(int)
	B

enum Outer:
	Wrap(Inner)
	Empty

def nested_value(value: Outer) -> int:
	match value:
		Outer.Wrap(Inner.A(inner)):
			return inner
		Outer.Wrap(Inner.B):
			return 0
		Outer.Empty:
			return -1
	return 0
`
	result := parseAndAnalyze(t, "backend_nested_match_patterns.elisa", src)
	output, err := backend.GenerateLLVMIR(result)
	if err != nil {
		t.Fatalf("GenerateLLVMIR returned error: %v", err)
	}

	checks := []string{
		"%Inner = type { i32, [1 x i64] }",
		"%Outer = type { i32, [2 x i64] }",
		"define i64 @nested_value(%Outer",
		"extractvalue %Outer",
		"extractvalue %Inner",
	}
	for _, check := range checks {
		if !strings.Contains(output, check) {
			t.Fatalf("expected output to contain %q, got:\n%s", check, output)
		}
	}
	if strings.Count(output, "icmp eq i32") < 3 {
		t.Fatalf("expected nested match lowering to compare multiple enum tags, got:\n%s", output)
	}
}
