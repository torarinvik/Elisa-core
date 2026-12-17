package main

import (
	"strings"
	"testing"
)

// Regression for the sview-via-reference equality codegen gap (FIXED).
//
// Comparing an `sview` obtained through a reference — e.g. a `dict.get` result bound with
// `is` (dict.get returns `sview&?`) — used to fail codegen two ways:
//   1. runtimeStringCompareInfo returned the operand type with its ref intact, so
//      ctx_string_views_eq was declared once as i64(ptr, StringView) and elsewhere as
//      i64(StringView, StringView) -> "conflicting LLVM function declaration".
//   2. Even peeling the type, emitExpr on an `sview&` operand loaded the POINTER, not the
//      StringView aggregate (value-context coercion loads scalars through a ref, not
//      aggregates) -> "call parameter type does not match function signature".
//
// Fix: stringCompareValueOperandType peels `sview&`->`sview` for the declared param types,
// and emitStringCompareOperandValue loads the StringView through the ref so the value
// matches. Both live in the runtime string-compare path.
//
// probe() finds the key and the stored view equals the query, returning 1; as a process
// exit code that is "exit status 1".
func TestSviewCompareThroughDictGetRuns(t *testing.T) {
	t.Parallel()
	status, out := s4CompileRun(t, `def probe() -> usize can[Memory.Allocate, Abort.Panic]:
    can Memory.Allocate, Abort.Panic:
        m: mutable dict[u64, sview] = {}
        m.put(1, sview("hello", 0, -1))
        hit: mutable usize = 0
        if m.get(1) is existing:
            if existing == sview("hello", 0, -1):
                hit <- hit + 1
        return hit

def main() -> int can[Memory.Allocate, Abort.Panic]:
    can Memory.Allocate, Abort.Panic:
        return probe().int()
`)
	if status == "BUILD-FAIL" && (strings.Contains(out, "conflicting LLVM function declaration") ||
		strings.Contains(out, "does not match function signature")) {
		t.Fatalf("sview-via-ref equality codegen REGRESSED: %s", out)
	}
	// probe() returns 1 (the stored view equals the query) -> exit status 1.
	if status != "RUNERR" || !strings.Contains(out, "exit status 1") {
		t.Fatalf("sview-via-ref equality: expected exit 1 (match found), got status=%s out=%q", status, out)
	}
}

// Regression for the static-literal specialization of the same path.  An sview reference
// compared with a literal used to pass the pointer directly to LLVMBuildExtractValue,
// crashing the compiler instead of returning a diagnostic.
func TestSviewCompareThroughDictGetWithLiteralRuns(t *testing.T) {
	t.Parallel()
	status, out := s4CompileRun(t, `def probe() -> usize can[Memory.Allocate, Abort.Panic]:
    can Memory.Allocate, Abort.Panic:
        m: mutable dict[u64, sview] = {}
        m.put(1, sview("hello", 0, -1))
        hit: mutable usize = 0
        if m.get(1) is existing:
            if existing == "hello":
                hit <- hit + 1
        return hit

def main() -> int can[Memory.Allocate, Abort.Panic]:
    can Memory.Allocate, Abort.Panic:
        return probe().int()
`)
	if status == "BUILD-FAIL" && (strings.Contains(out, "SIGSEGV") ||
		strings.Contains(out, "LLVMBuildExtractValue")) {
		t.Fatalf("sview-via-ref literal equality crashed codegen: %s", out)
	}
	if status != "RUNERR" || !strings.Contains(out, "exit status 1") {
		t.Fatalf("sview-via-ref literal equality: expected exit 1 (match found), got status=%s out=%q", status, out)
	}
}

func TestBoundedByteWindowText(t *testing.T) {
	expectRunsAtO0AndO2(t, `def check(data: view[u8]) -> i32 can[Abort.Panic]:
    text: sview = data.sview()
    return 1 if text.len != 3
    return 2 if data[1:1].sview().len != 0
    0 if text[0] == 'A' and text[1] == 0 and text[2] == 'B' else 3

def main() -> i32 can[Abort.Panic]:
    bytes: u8[5] = [88, 65, 0, 66, 89]
    check(bytes[1:4])
`)
}

func TestSViewByteBorrowRuns(t *testing.T) {
	expectRunsAtO0AndO2(t, `def check(data: view[u8]) -> bool can[Abort.Panic]:
    data.len == 3 and data[0] == 65 and data[1] == 0 and data[2] == 66

def borrow(text: sview) -> view[u8]:
    text

def main() -> i32 can[Abort.Panic]:
    bytes: u8[5] = [88, 65, 0, 66, 89]
    text: sview = bytes[1:4].sview()
    window: view[u8] = text
    0 if check(text) and text.check() and check(window) and check(borrow(text)) and borrow("").len == 0 else 1
`)
}

func TestByteViewLiteralRuns(t *testing.T) {
	expectRunsAtO0AndO2(t, `def literal() -> view[u8]:
    "abc"

def size(bytes: view[u8]) -> usize:
    bytes.len

def main() -> i32 can[Abort.Panic]:
    bytes: view[u8] = "é"
    return 1 if size("") != 0 or size("xyz") != 3 or bytes.len != 2
    0 if literal().len == 3 and literal()[1] == 98 else 2
`)
}
