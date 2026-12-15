# docs/130 — Resumable effects

A handler clause whose last parameter is `Effects::Resume[Reply, Answer]`, from
`std:effects.elisa`, receives the rest of the computation that performed the operation. Every
other clause replies at once, as a direct call.

```elisa
include "std:effects.elisa"

effect Ask:
    def get(seed: i64) -> i64

handler static Twice(offset: i64) for Ask:
    def get(seed: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::resume(move rest, seed + offset) + 1

def computed(start: i64) -> i64 can Ask:
    Ask.get(start) + Ask.get(2)

def answered() -> i64:
    can Ask with Twice(10):
        return computed(1)
```

`Effects::resume(rest, reply)` continues the computation to its next operation or its end and
returns the installation's answer. For an operation that returns nothing the clause takes
`Effects::Resume[void, Answer]` and calls `Effects::proceed(rest)`. `Effects::cancel(rest)`
releases the computation: its deferred code and destructors run, innermost first.
`std:generators.elisa` builds generators and two-way coroutines on this.

## Rules

- A continuation is linear: a clause resumes, cancels or moves it, once.
- The installation's body is one `return helper(arguments)` (or `return try helper(arguments)`
  for a helper that can fail), outside any other installation.
- Around a helper that can fail, a clause continues the computation only in tail position.
- A continuation can outlive its installation through the answer, a capture or a global. The
  captures, the helper's arguments and what its operations send may then hold no reference or
  view, and the answer may own no region storage.
- A capture is read again by every operation, so it must be a value that can be copied.
- An operation replies with a plain value, not with an error.
- Deferred code cannot perform an operation of a resumable handler.
- Type parameters of a suspended helper must be known at the installation.

Every refusal has its own diagnostic. `compiler/test/fixtures/resumable_effects` holds one
program for each, next to the programs that must run.

## Implementation

`semantic/effect_resumable_generation.go` generates the functions around each installation: a
start, a driver loop that calls the clauses, and placeholders that carry a role in an
`@elisa_effect` annotation, which source code cannot write. `backend/llvm_resumable_effects.go`
turns the roles into LLVM attributes and gives every call that can suspend an exit for
cancellation. `backend/llvmnative/resumableeffects` then makes the helpers switched-resume
coroutines and replaces the placeholders, at every optimization level.

A suspended computation lives in a delimiter, allocated on the heap once per installation and
freed when the computation ends or is cancelled. The delimiter holds the captures, the result, the region of the
computation and a fixed arena for helper frames; deeper chains spill to the heap. An answer
that owns region storage is built in the delimiter's region, which the caller's region adopts.

## Relation to `@resumable`

`@resumable` with an explicit `Suspension` (`parser/resumption.go`) splits one function at one
named suspension point and needs no coroutine. Stage1 supports it too and programs written for
both compilers use it, so it stays. New code should use handlers.
