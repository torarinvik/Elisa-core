package main

import (
	"strings"
	"testing"
)

const mustConsumePrelude = `linear struct Rest:
    state: i64

enum Step:
    Yielded(value: i64, rest: Rest)
    Done(total: i64)

def spend(rest: Rest) -> i64:
    state: i64 = rest.state
    _ = move rest
    state

def after(rest: Rest) -> Step:
    state: i64 = spend(move rest)
    return Step.Done(state) if state == 0
    Step.Yielded(state, Rest{state: state - 1})

def maybe(state: i64) -> Rest?:
    return Rest{state: state} if state > 0
    null

`

// Each program returns zero only when ownership of a must-consume value follows the
// control flow: into the payload of an enum, through a loop and out of an optional.
func TestMustConsumeValuesFollowControlFlow(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"an arm takes the payload and gives the variable a new value": `def main() -> i64:
    total: i64 = while true |step: Step = after(Rest{state: 3}), seen: i64 = 0| -> seen:
        match move step:
            Step.Yielded(value, rest):
                seen <- seen + value
                step <- after(move rest)
            Step.Done(final):
                seen <- seen * 10 + final
                break
    total - 60
`,
		"only a break leaves an endless loop": `def main() -> i64:
    rest: mutable Rest = Rest{state: 0}
    turns: mutable i64 = 0
    while true:
        turns <- turns + 1 + spend(move rest)
        break if turns > 3
        rest <- Rest{state: 0}
    turns - 4
`,
		"a condition binds the value of an optional": `def main() -> i64:
    if maybe(2) is rest:
        return spend(move rest) - 2
    9
`,
		"a struct is taken apart and a field is filled again": `linear struct Holder:
    total: mutable i64
    rest: mutable Rest?

def emptied(holder: Holder) -> i64:
    total: i64 = holder.total
    if move holder.rest is rest:
        return total + spend(move rest)
    total

def main() -> i64:
    holder: mutable Holder = Holder{total: 5, rest: Rest{state: 3}}
    taken: Rest? = move holder.rest
    holder.rest <- Rest{state: 7}
    first: i64 = spend(move got) if move taken is got else 0
    first * 10 + emptied(move holder) - 42
`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if status, output := s4CompileRun(t, mustConsumePrelude+body); status != "RAN" {
				t.Fatalf("got status=%s output=%q", status, output)
			}
		})
	}
}

func TestMustConsumeValuesCannotBeLost(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ body, want string }{
		"an arm forgets the payload": {`def main() -> i64:
    match move after(Rest{state: 3}):
        Step.Yielded(value, rest):
            return value
        Step.Done(final):
            return final
`, "must be consumed"},
		"a break leaves the value": {`def main() -> i64:
    rest: mutable Rest = Rest{state: 0}
    turns: mutable i64 = 0
    while true:
        turns <- turns + 1
        break if turns > 3
        _ = spend(move rest)
        rest <- Rest{state: 0}
    turns - 4
`, "must be consumed"},
		"a condition's binder is dropped": {`def main() -> i64:
    if maybe(2) is rest:
        return 0
    9
`, "must be consumed"},
		"the matched value is used again": {`def main() -> i64:
    step: Step = after(Rest{state: 3})
    total: i64 = match move step:
        Step.Yielded(value, rest):
            value + spend(move rest)
        Step.Done(final):
            final
    match move step:
        Step.Yielded(value, rest):
            return value + spend(move rest)
        Step.Done(final):
            return final + total
`, "consumed"},
		"a field is moved twice": {`linear struct Holder:
    rest: Rest?

def main() -> i64:
    holder: Holder = Holder{rest: Rest{state: 3}}
    first: i64 = spend(move rest) if move holder.rest is rest else 0
    first + (spend(move rest) if move holder.rest is rest else 0)
`, "consumed"},
		"one of two fields is left": {`linear struct Pair:
    first: Rest
    second: Rest

def main() -> i64:
    pair: Pair = Pair{first: Rest{state: 1}, second: Rest{state: 2}}
    first: Rest = move pair.first
    spend(move first) - 1
`, "must be consumed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status, output := s4CompileRun(t, mustConsumePrelude+test.body)
			if status != "REJECTED" || !strings.Contains(output, test.want) {
				t.Fatalf("got status=%s output=%q, want a refusal containing %q", status, output, test.want)
			}
		})
	}
}

// A container literal meets an optional container as the container, wrapped afterwards.
func TestContainerLiteralForAnOptional(t *testing.T) {
	t.Parallel()
	status, output := s4CompileRun(t, `def pair(number: i64) -> darray[i64]?:
    return [number, number] if number > 3
    null

def size(number: i64) -> i64:
    if pair(number) is values:
        return values.count.i64() + values[1]
    0

def main() -> i64:
    size(4) + size(1) - 6
`)
	if status != "RAN" {
		t.Fatalf("got status=%s output=%q", status, output)
	}
}

// A comprehension stored in a global is built in storage that outlives the function.
func TestComprehensionStoredInAGlobal(t *testing.T) {
	t.Parallel()
	status, output := s4CompileRun(t, `global mutable seen: mutable darray[i64] = zeroed

def fill(step: i64) -> void:
    can Global.Write:
        seen <- [step + index for index in 0..<4]

def noise(depth: i64) -> i64:
    values: darray[i64] = [depth * 7 for _ in 0..<64]
    values[3]

def main() -> i64:
    can Global{Read,Write}:
        fill(5)
        _ = noise(3)
        seen[0] + seen[3] - 13
`)
	if status != "RAN" {
		t.Fatalf("got status=%s output=%q", status, output)
	}
}
