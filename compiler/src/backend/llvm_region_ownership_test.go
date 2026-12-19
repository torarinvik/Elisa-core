//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// `return move r` hands the region to the caller. The frame's exit still frees its local,
// so the move must empty the local first, or the caller receives freed memory.
func TestReturnedRegionIsEmptiedBeforeTheFrameFreesIt(t *testing.T) {
	src := `def make() -> Arena:
    region r(4096)
    return move r

def main() -> i64:
    a: Arena = make()
    destroy a
    0
`
	result := parseAndAnalyzeBackendTest(t, "returned_region_emptied.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	body := functionBody(t, output, "make")
	load := strings.Index(body, "load %Arena, ptr %r")
	zero := strings.LastIndex(body, "store %Arena zeroinitializer, ptr %r")
	free := strings.Index(body, "call void @arena_free(ptr %r)")
	if load < 0 || zero < load || free < zero {
		t.Fatalf("the moved region must be loaded, then emptied, then freed:\n%s", body)
	}
}
