package main

import "testing"

// A function inside a module reads the module's own constants by their short name wherever the
// backend evaluates a constant itself: as a loop bound, an array index and an array length.
const moduleConstantBodyProgram = `
module Places:
    public:
        const COUNT: u32 = 5

        def summed(base: u32) -> u32:
            values: mutable u32[COUNT] = zeroed
            for index in 0..<COUNT:
                values[index] <- base + index
            values[1] + values[COUNT - 1]

        def last(base: u32) -> u32:
            values: mutable u32[COUNT] = zeroed
            values[COUNT - 1] <- base
            values[4]

@test
def module_constant_body() -> void:
    can Abort.Panic:
        if Places::summed(10) != 25:
            panic("loop bound and index")
        if Places::last(1) != 1:
            panic("constant index")
`

func TestModuleConstantInFunctionBody(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "module_constant_body", moduleConstantBodyProgram)
	assertAllPassed(t, exit, stdout, stderr, "module_constant_body")
}
