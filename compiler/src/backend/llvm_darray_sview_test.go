//go:build cgo

package backend

import (
	"strings"
	"testing"
)

func TestGenerateLLVMIRDArraySViewKeepsBackingNonNullAndSupportsBorrowedReceiver(t *testing.T) {
	src := `def view(items: mutable darray[u8]&) -> sview:
    return items.as_sview()
`
	result := parseAndAnalyzeBackendTest(t, "backend_darray_sview_nonnull.elisa", src)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	for _, expected := range []string{
		"darray.sview.empty.backing",
		"darray.sview.data.valid",
		"darray.sview.count",
	} {
		if !strings.Contains(output, expected) {
			t.Fatalf("expected borrowed darray sview lowering to preserve %q, got:\n%s", expected, output)
		}
	}
}

func TestByteViewSViewBorrowsWithoutScanning(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "borrowed_bytes.elisa", `def borrow[@r](bytes: view[u8] @r) -> sview @r:
    bytes.sview()
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "call ") && (strings.Contains(line, "strlen") || strings.Contains(line, "memcpy") || strings.Contains(line, "arena_alloc")) {
			t.Fatalf("unexpected scan, copy or allocation: %s", line)
		}
	}
	if !strings.Contains(output, "darray.sview.data.valid") {
		t.Fatal("missing empty-view backing selection")
	}
}
