package main

import (
	"strings"
	"testing"
)

// Where a fixed-size array `T[N]` is expected, `[value for index in start..<end]` with
// compile-time bounds fills it directly. The length may be a literal or a constant of the
// enclosing module, the range may start anywhere, and the elements may be structs.
const fixedArrayComprehensionBody = `
module Places:
    public:
        const COUNT: u32 = 5
        const FIRST: u32 = 2

        struct Place:
            buffer: u64
            offset: u32

        def offsets(base: u32) -> u32[COUNT]:
            values: u32[COUNT] = [base + index for index in 0..<COUNT]
            values

        def shifted(base: u32) -> u32:
            values: u32[3] = [base * index for index in FIRST..<FIRST + 3]
            values[0] + values[2]

        def places(first: u64) -> u64:
            rows: array[Place, 4] = [Place{buffer: first * index.u64(), offset: index} for index in 0..<4]
            rows[3].buffer + rows[2].offset.u64()

        def sevens() -> u32:
            values: u32[3] = [7 for _ in 0..<3]
            values[0] + values[1] + values[2]

@test
def fixed_array_comprehension() -> void:
    can Abort.Panic:
        offsets: u32[5] = Places::offsets(10)
        if offsets[0] != 10 or offsets[4] != 14:
            panic("module constant length")
        if Places::shifted(1) != 6:
            panic("range from a constant start")
        if Places::places(5) != 17:
            panic("struct elements")
        if Places::sevens() != 21:
            panic("discarded binder")
`

func TestFixedArrayComprehension(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "fixed_array_comprehension", fixedArrayComprehensionBody)
	assertAllPassed(t, exit, stdout, stderr, "fixed_array_comprehension")
	_, ir, _ := compileStressProgram(t, "fixed_array_comprehension_ir", fixedArrayComprehensionBody)
	if strings.Contains(ir, "list.comp.result") {
		t.Fatalf("a fixed-size array comprehension still builds a darray")
	}
}

// A range whose length differs from the array's is refused with both lengths, and a range
// whose length is known only at run time still builds a darray, which the array does not take.
func TestFixedArrayComprehensionRefusals(t *testing.T) {
	t.Parallel()
	expectEnumProgramError(t, "fixed_array_comprehension_short.elisa", `
def short(base: u32) -> u32:
    values: u32[5] = [base + index for index in 0..<4]
    values[0]
`, "array comprehension expects 5 elements, got 4")
	expectEnumProgramError(t, "fixed_array_comprehension_dynamic.elisa", `
def dynamic(count: u32) -> u32:
    values: u32[4] = [index * 2 for index in 0..<count]
    values[1]
`, `variable "values" expects u32[4], got darray[u32]`)
}
