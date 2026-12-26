package main

import (
	"strings"
	"testing"
)

const staticIfValuePrograms = `const WIDE: i64 = CHOICE

error Refusal:
    Wrong

def limited(count: i64) -> i64 error[Refusal]:
    raise Refusal.Wrong if count > 3
    count

def in_block(count: i64) -> i64:
    found =
        base = count * 4
        static if WIDE == 1:
            added = 6
            base + added
        static elif WIDE == 2:
            if count > 5:
                0
            else:
                base
        static else:
            static if WIDE == 3:
                match count:
                    2: 30
                    _: 31
            static else:
                40
    found

def in_match(count: i64) -> i64:
    found: i64 = match count:
        1: 3
        _:
            static if WIDE == 1:
                count
            static else:
                count + 10
    found

def in_branch(count: i32) -> i32:
    found =
        if count == 1:
            20
        else:
            static if WIDE == 1:
                count
            static else:
                count + 10
    found

def in_loop(count: i64) -> i64:
    for index in 0..<count |total: i64 = 0| -> total:
        total <-
            static if WIDE == 1:
                total + index
            static else:
                index

def in_catch(count: i64) -> i64:
    found: i64 = catch limited(count):
        value:
            static if WIDE == 1:
                value
            static else:
                value + 10
        Refusal.Wrong:
            static if WIDE == 1:
                50
            static else:
                60
    found

def leaves(count: i64) -> i64:
    found: i64 =
        if count > 1:
            static if WIDE == 1:
                return count + 1
            static else:
                count
        else:
            4
    found * 100

def pair(count: i64) -> i64:
    first, second =
        static if WIDE == 1:
            count, 5
        static else:
            6, count
    first * 10 + second

# The other branches are not for this target, so nothing in them is checked.
def unchecked() -> i64:
    found: i64 =
        static if WIDE > 0:
            7
        static else:
            missing("text")
    found

@test
def bt() -> void:
    assert(in_block(2) == BLOCK)
    assert(in_match(1) == 3 and in_match(2) == CHOSEN)
    assert(in_branch(1) == 20 and in_branch(2) == CHOSEN)
    assert(in_loop(4) == LOOP)
    assert(in_catch(2) == CHOSEN and in_catch(4) == WRONG)
    assert(leaves(2) == LEFT)
    assert(pair(2) == PAIR)
    assert(unchecked() == 7)
`

// The last value of the selected branch is the value of the block that a static if ends.
func TestStaticIfAsTheLastValueOfABlock(t *testing.T) {
	for choice, values := range map[string][]string{
		"1": {"BLOCK", "14", "CHOSEN", "2", "LOOP", "6", "WRONG", "50", "LEFT", "3", "PAIR", "25"},
		"2": {"BLOCK", "8", "CHOSEN", "12", "LOOP", "3", "WRONG", "60", "LEFT", "200", "PAIR", "62"},
		"3": {"BLOCK", "30", "CHOSEN", "12", "LOOP", "3", "WRONG", "60", "LEFT", "200", "PAIR", "62"},
		"4": {"BLOCK", "40", "CHOSEN", "12", "LOOP", "3", "WRONG", "60", "LEFT", "200", "PAIR", "62"},
	} {
		t.Run(choice, func(t *testing.T) {
			runEnumHierarchyProgram(t, "static_if_value.elisa", strings.NewReplacer(append(values, "CHOICE", choice)...).Replace(staticIfValuePrograms))
		})
	}
}

// Whichever branch the target takes, a value without a static else is refused. So is a choice that
// is not known before the program is built, and a store to an outer name in the selected branch.
func TestStaticIfThatIsNoValueOfABlock(t *testing.T) {
	const noElse = "an `if` used as a value must have a final `else`"
	const unknown = "a `static if` used as a value needs a condition that is known before the program is built"
	for name, test := range map[string]struct{ body, message string }{
		"block":  {"    found: i64 =\n        static if CONDITION:\n            count\n    found", noElse},
		"branch": {"    found: i64 =\n        if count > 1:\n            static if CONDITION:\n                count\n        else:\n            3\n    found", noElse},
		"arm":    {"    found: i64 = match count:\n        1: 2\n        _:\n            static if CONDITION:\n                count\n    found", "match expression arm must end with an expression"},
		"end":    {"    static if CONDITION:\n        count", "may fall through without returning a value"},
		"elif":   {"    static if CONDITION:\n        count\n    static elif not CONDITION:\n        3", "may fall through without returning a value"},
	} {
		for _, condition := range []string{"true", "false"} {
			t.Run(name+" "+condition, func(t *testing.T) {
				expectEnumProgramError(t, "static_if_no_else.elisa", "def chosen(count: i64) -> i64:\n"+strings.ReplaceAll(test.body, "CONDITION", condition)+"\n\ndef main() -> i32:\n    0\n", test.message)
			})
		}
	}
	for name, test := range map[string]struct{ parameter, condition, branch, message string }{
		"runtime condition":             {"count", "count > 1", "7", unknown},
		"parameter named as a constant": {"WIDE", "WIDE == 2", "7", "static if condition must be a compile-time bool"},
		"outer name":                    {"count", "WIDE == 2", "other <- 3\n            7", "value block may not mutate the outer binding"},
	} {
		t.Run(name, func(t *testing.T) {
			expectEnumProgramError(t, "static_if_refused.elisa", "const WIDE: i64 = 2\n\ndef chosen("+test.parameter+": i64) -> i64:\n    other: mutable i64 = 0\n    found: i64 =\n        static if "+test.condition+":\n            "+test.branch+"\n        static else:\n            8\n    found + other\n\ndef main() -> i32:\n    0\n", test.message)
		})
	}
}

// A list made in the selected branch moves out of the block, and later lists do not overwrite it.
func TestListFromAStaticIfOutlivesItsBlock(t *testing.T) {
	t.Setenv("ASAN_OPTIONS", "detect_leaks=0:abort_on_error=1")
	exit, stdout, stderr := runStressProgram(t, "static_if_block_list", `
def filled(count: i64, value: i64) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        made: darray[i64] =
            static if true:
                out: mutable darray[i64] = []
                while out.len.i64() < count |out|:
                    out.push(value)
                out
            static else:
                []
        made

@test
def lists_live() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        first: darray[i64] = filled(50000, 7)
        second: darray[i64] = filled(40000, 5)
        assert(first.len == 50000 and second.len == 40000)
        for value in first:
            assert(value == 7)
        for value in second:
            assert(value == 5)
`, "-link", "-fsanitize=address")
	if strings.Contains(stderr, "clang not available") {
		t.Skip("clang not available")
	}
	assertAllPassed(t, exit, stdout, stderr, "lists_live")
}
