package main

import (
	"strings"
	"testing"
)

const staticIfTailPrograms = `struct Pair:
    left: i64
    right: i64

def list_of(count: i64) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    static if CONDITION:
        text: mutable darray[u8] = []
        while text.len.i64() < count |text|:
            text.push(7)
        text
    static else:
        []

def returned_list(count: i64) -> darray[u8] can[Abort.Panic, Memory.Allocate]:
    static if CONDITION:
        text: mutable darray[u8] = []
        while text.len.i64() < count |text|:
            text.push(7)
        return text
    static else:
        return [1]

def in_if(count: i64) -> i64:
    if count > 0:
        static if CONDITION:
            7
        static else:
            8
    else:
        3

def in_match(count: i64) -> i64:
    match count:
        2:
            static if CONDITION:
                7
            static else:
                8
        _:
            3

def in_grant(count: i64) -> i64:
    can Memory.Allocate:
        static if CONDITION:
            count + 5
        static else:
            count + 6

def if_inside(count: i64) -> i64:
    static if CONDITION:
        return 7 if count == 2
        if count > 2:
            4
        else:
            3
    static else:
        8

def nested(count: i64) -> i64:
    static if CONDITION:
        static if not CONDITION:
            count
        static elif CONDITION:
            7
        static else:
            6
    static else:
        8

def loop_list(count: i64) -> darray[i64] can[Abort.Panic, Memory.Allocate]:
    static if CONDITION:
        for step in 0 ..< count |out: darray[i64] = []| -> out:
            out.push(step)
    static else:
        []

def loop_sum(count: i64) -> i64:
    static if CONDITION:
        for step in 0 ..< count |sum: i64 = 0| -> sum:
            sum <- sum + step
    static else:
        8

def pair(count: i64) -> Pair:
    static if CONDITION:
        Pair{left: count, right: 7}
    static else:
        Pair{left: count, right: 8}

@test
def bt() -> void:
    assert(list_of(3).len == LIST)
    assert(returned_list(3).len == RETURNED)
    assert(in_if(2) == CHOSEN and in_if(0) == 3)
    assert(in_match(2) == CHOSEN and in_match(1) == 3)
    assert(in_grant(2) == CHOSEN)
    assert(if_inside(2) == CHOSEN and if_inside(9) == LARGE)
    assert(nested(2) == CHOSEN)
    assert(loop_list(3).len == LIST)
    assert(loop_sum(4) == SUM)
    assert(pair(2).right == CHOSEN)
`

// The last value of the selected branch of a `static if` is the function's result, wherever a
// plain `if` could stand in its place.
func TestStaticIfAsTheLastExpressionOfAFunction(t *testing.T) {
	for name, values := range map[string][]string{
		"first branch": {"CONDITION", "true", "LIST", "3", "RETURNED", "3", "CHOSEN", "7", "LARGE", "4", "SUM", "6"},
		"else branch":  {"CONDITION", "false", "LIST", "0", "RETURNED", "1", "CHOSEN", "8", "LARGE", "8", "SUM", "8"},
	} {
		t.Run(name, func(t *testing.T) {
			runEnumHierarchyProgram(t, "static_if_tail.elisa", strings.NewReplacer(values...).Replace(staticIfTailPrograms))
		})
	}
}

func TestStaticIfWithoutAValueIsStillRefused(t *testing.T) {
	expectEnumProgramError(t, "static_if_no_else.elisa", `def chosen() -> i64:
    static if false:
        7

def main() -> i32:
    0
`, "may fall through without returning a value")
	expectEnumProgramError(t, "static_if_view.elisa", `def chosen() -> view[u8] can[Abort.Panic, Memory.Allocate]:
    static if true:
        text: mutable darray[u8] = []
        text.push(7)
        text[:]
    static else:
        panic("none")

def main() -> i32 can[Abort.Panic, Memory.Allocate]:
    0
`, "escape")
}

// A list built inside the selected branch lies in the region that the caller provides, so it
// outlives the function, and lists made after the call do not overwrite it.
func TestListReturnedFromAStaticIfOutlivesTheFunction(t *testing.T) {
	t.Setenv("ASAN_OPTIONS", "detect_leaks=0:abort_on_error=1")
	exit, stdout, stderr := runStressProgram(t, "static_if_returned_list", `
def returned(count: i64) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        static if true:
            out: mutable darray[i64] = []
            while out.len.i64() < count |out|:
                out.push(7)
            return out
        static else:
            return []

def last(count: i64) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        static if false:
            []
        static else:
            out: mutable darray[i64] = []
            while out.len.i64() < count |out|:
                out.push(5)
            out

@test
def lists_live() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        first: darray[i64] = returned(50000)
        second: darray[i64] = last(50000)
        third: darray[i64] = returned(40000)
        assert(first.len == 50000 and second.len == 50000 and third.len == 40000)
        for value in first:
            assert(value == 7)
        for value in second:
            assert(value == 5)
        for value in third:
            assert(value == 7)
`, "-link", "-fsanitize=address")
	if strings.Contains(stderr, "clang not available") {
		t.Skip("clang not available")
	}
	assertAllPassed(t, exit, stdout, stderr, "lists_live")
}
