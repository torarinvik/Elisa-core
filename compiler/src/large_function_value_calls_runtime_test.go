package main

import "testing"

// A function value passes and returns an aggregate of 1 KiB or more through memory, as a
// direct call does, whether it is a plain function or a closure with captures.
func TestLargeValuesThroughFunctionValues(t *testing.T) {
	t.Parallel()
	status, output := s4CompileRun(t, `struct Big:
    first: i64
    middle: i64[300] = []
    last: i64

def big(value: i64) -> Big:
    Big{first: value, last: value + 1}

def total(scale: i64, held: Big) -> i64:
    held.first * scale + held.last

def apply(call: fn(i64, Big) -> i64, held: Big) -> i64:
    call(10, held)

def next(held: Big) -> Big:
    big(held.first + 1)

def twice(call: fn(Big) -> Big, held: Big) -> Big:
    call(call(held))

def main() -> i64:
    extra: i64 = 5
    plain: i64 = apply(total, big(2)) - 23
    captured: i64 = apply(fn (scale: i64, held: Big) -> i64 => held.last + extra + scale, big(1)) - 17
    returned: i64 = twice(next, big(2)).last - 5
    from_closure: i64 = twice(fn (held: Big) -> Big => big(held.first + extra), big(2)).last - 13
    plain * 1000 + captured * 100 + returned * 10 + from_closure
`)
	if status != "RAN" {
		t.Fatalf("got status=%s output=%q", status, output)
	}
}
