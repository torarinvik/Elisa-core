package main

import "testing"

// as_cstr on a mutable darray parameter NUL-terminates the caller's buffer, growing it
// by one slot when full, so the parameter carries the caller's region exactly as a
// push on it does.
const cstrParamRegionBody = `
def terminate(bytes: mutable darray[u8]&) -> i64:
    text: cstr = bytes.as_cstr()
    return text[0].i64()

def fill_and_terminate(bytes: mutable darray[u8]&) -> i64:
    for each in 0..<40:
        bytes.push(97.u8())
    return terminate(bytes)

@test
def cstr_on_mutable_parameter() -> void:
    region scratch(4096):
        bytes: mutable darray[u8] @scratch = []
        if fill_and_terminate(bytes) != 97:
            panic("as_cstr on a parameter read the wrong first byte")
        if bytes.count != 40:
            panic("as_cstr on a parameter changed the count")
`

func TestCstrOnMutableParameterThreadsCallerRegion(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "cstr_param_region", cstrParamRegionBody)
	assertAllPassed(t, exit, stdout, stderr, "cstr_on_mutable_parameter")
}
