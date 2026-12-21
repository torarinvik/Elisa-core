package semantic

import (
	"strings"
	"testing"
)

// A function that returns owned memory has its whole body wrapped in a compiler-made region.
// Its outermost statements stay outermost: `defer function` is accepted there and still
// rejected inside a nested block.
func TestDeferFunctionInBodyThatAllocates(t *testing.T) {
	const prelude = `
struct Rows:
    rows: darray[i64]
    count: i64

def close(handle: i64) -> i32:
    0
`
	for _, tc := range []struct {
		name, body string
		rejected   bool
	}{
		{"outermost", `
def gather(handle: i64, ranges: view[i64]) -> Rows can[Abort.Panic, Memory.Allocate]:
    defer function:
        _ = close(handle)
    for request in 0..<ranges.len |rows: mutable darray[i64] = []| -> Rows{rows: rows, count: 1}:
        rows.push(ranges[request])
`, false},
		{"nested", `
def gather(handle: i64, ranges: view[i64]) -> Rows can[Abort.Panic, Memory.Allocate]:
    if handle > 0:
        defer function:
            _ = close(handle)
    for request in 0..<ranges.len |rows: mutable darray[i64] = []| -> Rows{rows: rows, count: 1}:
        rows.push(ranges[request])
`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", prelude+tc.body).Errors()
			rejected := false
			for _, err := range errs {
				if !strings.Contains(err, "outermost function scope") {
					t.Fatalf("unexpected error: %v", err)
				}
				rejected = true
			}
			if rejected != tc.rejected {
				t.Fatalf("rejected = %v, want %v", rejected, tc.rejected)
			}
		})
	}
}
