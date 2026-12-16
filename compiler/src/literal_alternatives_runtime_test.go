package main

import "testing"

// A later alternative inside a payload pattern was compared as an i64 whatever the field's
// type: `1 | -3` in an i32 field gave invalid LLVM.
const literalAlternativesBody = `
enum Token:
    Number(value: i32, negative: bool)
    Word(text: sview)

def classify(token: Token) -> i64:
    return match token:
        Token.Number(1 | -3 | -4, true): 1
        Token.Word("null" | "zeroed"): 2
        _: 3

@test
def later_alternatives_match() -> void:
    can Abort.Panic:
        panic("number") if classify(Token.Number(-3, true)) != 1 or classify(Token.Number(-4, true)) != 1
        panic("other number") if classify(Token.Number(3, true)) != 3 or classify(Token.Number(-3, false)) != 3
        panic("word") if classify(Token.Word("zeroed")) != 2 or classify(Token.Word("zero")) != 3
`

func TestLiteralAlternativesCompareAtTheFieldsType(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "literal_alternatives", literalAlternativesBody)
	assertAllPassed(t, exit, stdout, stderr, "later_alternatives_match")
}
