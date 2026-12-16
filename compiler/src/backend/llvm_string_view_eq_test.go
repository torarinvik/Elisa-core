//go:build cgo

package backend

import (
	"strings"
	"testing"
)

func TestGenerateLLVMIRLowersStringViewLiteralEquality(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_sview_literal_eq.elisa", `def is_hello(text: sview) -> bool:
    return text == "hello"

def literal_left(text: sview) -> bool:
    return "hello" == text

def valid_suffix(view: sview) -> bool:
    return any suffix in ["u", "u8", "usize"] where view == suffix
`)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("generateLLVMIRWithDefaultPackedLoweringForTest returned error: %v", err)
	}
	for _, check := range []string{
		"define i1 @is_hello(",
		"define i1 @literal_left(",
		"define i1 @valid_suffix(",
		"svlit.len.eq = icmp eq i64",
		"svlit.data.nonnull = icmp ne ptr",
		"svlit.valid = and i1",
		"call i64 @ctx_string_view_eq(",
	} {
		if !strings.Contains(output, check) {
			t.Fatalf("expected sview/string-literal equality lowering to include %q, got:\n%s", check, output)
		}
	}
	if strings.Contains(output, "call i64 @ctx_string_view_eq(%StringView %text") {
		t.Fatalf("expected direct literal equality to use specialized lowering, got runtime helper call:\n%s", output)
	}
}

func TestGenerateLLVMIRLowersTrustedRawU8RefSliceDirectly(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_raw_u8_ref_slice.elisa", `def window(source: u8&, start: usize, end: usize) -> sview:
    trusted Unsafe.PointerCast:
        return source[start:end]
`)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("generateLLVMIRWithDefaultPackedLoweringForTest returned error: %v", err)
	}
	for _, check := range []string{
		"define %StringView @window(",
		"rawstrslice.data = getelementptr i8, ptr %source",
		"rawstrslice.len = sub i64",
		"rawstrslice.view.data = insertvalue %StringView",
		"rawstrslice.view.len = insertvalue %StringView",
	} {
		if !strings.Contains(output, check) {
			t.Fatalf("expected raw u8& slicing lowering to include %q, got:\n%s", check, output)
		}
	}
	if strings.Contains(output, "call %StringView @ctx_string_view") || strings.Contains(output, "call %StringView @ctx_string_view_slice") {
		t.Fatalf("expected raw u8& slicing to build StringView directly, got runtime helper call:\n%s", output)
	}
}

func TestGenerateLLVMIROmittedSliceBounds(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "slice.elisa", `def size(values: view[i64]) -> usize:
    return values[:][1:][:2].len

def fixed() -> usize:
    values: i64[2] = [1, 2]
    return values[:].len

def suffix(text: sview) -> sview:
    return text[1:]
`)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "@ctx_string_view_slice(") || !strings.Contains(output, "i64 -1)") {
		t.Fatalf("missing string suffix lowering: %s", output)
	}
}
