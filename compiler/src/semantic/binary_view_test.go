package semantic

import (
	"strings"
	"testing"
)

func TestBinaryBytesRejectsUnsafeRepresentations(t *testing.T) {
	for _, tc := range []struct{ name, fields, want string }{
		{"internal padding", "first: u8\n    second: u32", "cannot expose padding"},
		{"tail padding", "first: u32\n    second: u8", "cannot expose padding"},
		{"reference", "address: u32&", "requires fixed-width numbers"},
		{"array padding", "items: u8[3]\n    next: u32", "cannot expose padding"},
		{"invalid array element", "items: bool[3]", "requires fixed-width numbers"},
		{"restricted bits", "flag: bool", "requires fixed-width numbers"},
		{"private", "private:\n        secret: u32", "requires fixed-width numbers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "@fixed_layout\nstruct Record:\n    " + tc.fields + `

def inspect(values: view[Record]) -> usize:
    bytes = binary_bytes(values)
    bytes.len
`
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "binary.elisa", src)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), tc.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestBinaryBytesReadOnlyBorrow(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"escape", `def leak() -> view[u8]:
    local: u32[2] = [1, 2]
    binary_bytes(local[0:2])
`, "function-local storage"},
		{"write", `def mutate(source: mutable view[u32]) -> void:
    bytes = binary_bytes(source)
    bytes[0] <- 1
`, "read-only view"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "borrow.elisa", tc.body)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), tc.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestBinaryViewRejectsInvalidTargets(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"boolean", `def inspect(bytes: view[u8]) -> void:
    _ = binary_view[bool](bytes)
`, "requires fixed-width numbers"},
		{"wrong input", `def inspect(words: view[u32]) -> void:
    _ = words.binary_view[u16]()
`, "requires a dense view[u8]"},
		{"padding", `@fixed_layout
struct Record:
    tag: u8
    value: u32

def inspect(bytes: view[u8]) -> void:
    _ = binary_view[Record](bytes)
`, "cannot expose padding"},
		{"pointer", `def inspect(bytes: view[u8]) -> void:
    _ = binary_view[u32&](bytes)
`, "requires fixed-width numbers"},
		{"unwrap escape", `def leak(fallback: view[u32]) -> view[u32]:
    local: u8[4] = [1, 2, 3, 4]
    result: view[u32] = get binary_view[u32](local[0:4]) else return fallback
    result
`, "function-local storage"},
		{"escape", `def leak() -> view[u32]?:
    local: u8[4] = [1, 2, 3, 4]
    binary_view[u32](local[0:4])
`, "function-local storage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "binary.elisa", tc.source)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), tc.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestBinaryViewUnwrapRetainsStorage(t *testing.T) {
	for _, expression := range []string{
		"binary_view[u32](binary_bytes(storage[0:2]))",
		"storage[0:2].binary_bytes().binary_view[u32]()",
	} {
		src := "def inspect(storage: mutable darray[u32]&) -> i32 can[Memory.Allocate, Abort.Panic]:\n    data = get " + expression + " else return 1\n    storage.push(7)\n    data[0].i32()\n"
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "stale.elisa", src)
		if !strings.Contains(strings.Join(result.Errors(), "\n"), "storage dependency facts were invalidated") {
			t.Fatalf("%s: %v", expression, result.Errors())
		}
	}
}
