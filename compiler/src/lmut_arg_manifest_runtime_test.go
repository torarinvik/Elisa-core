package main

import "testing"

// docs/120 §8 goldens: the arg-manifest form. `lmut` values follow affine value semantics
// at the source level (every mutation is a reassignment that names the value) and mutate
// in place at the machine level. The bridge: a mutating call is written as a reassignment
// of the values it mutates — `x <- x.method(…)`, `t, b <- f(…, t, …, b, …)` — where the
// call returns void and the targets are the mutable bindings it mutates. It erases to just
// the call (zero overhead), so the reassignment is pure source-level dataflow.
const argManifestBody = `
struct T:
    n: mutable i64

def bump(v: i64, a: lmut T, b: lmut T) -> void:
    a.n <- a.n + v
    b.n <- b.n + 1

def push1(b: lmut T) -> void:
    b.n <- b.n + 100

@test
def arg_manifest_multi_and_single() -> void:
    a: mutable T = T{n: 0}
    b: mutable T = T{n: 0}
    # multi-target manifest: this line mutates a and b (no comment needed)
    a, b <- bump(5, a, b)
    if a.n != 5 or b.n != 1:
        panic("multi-target manifest wrong")
    # single-target manifest: this line mutates b
    b <- push1(b)
    if b.n != 101:
        panic("single-target manifest wrong")

@test
def arg_manifest_chained_in_sequence() -> void:
    b: mutable T = T{n: 0}
    b <- push1(b)
    b <- push1(b)
    b <- push1(b)
    if b.n != 300:
        panic("sequential manifest threading wrong")
`

func TestLmutArgManifest(t *testing.T) {
	t.Parallel()
	exit, stdout, stderr := runStressProgram(t, "arg_manifest", argManifestBody)
	assertAllPassed(t, exit, stdout, stderr, "arg_manifest_multi_and_single", "arg_manifest_chained_in_sequence")
}

func TestLmutFallibleManifest(t *testing.T) {
	expectRunsAtO0AndO2(t, `error Failure:
    Stop

struct Draft:
    count: mutable i64

def add(draft: lmut Draft, stop: bool) -> void error[Failure]:
    draft.count <- draft.count + 1
    raise Failure.Stop if stop

def apply(draft: lmut Draft, stop: bool) -> void error[Failure]:
    draft <- try add(draft, stop)
    draft.count <- draft.count + 10

def run(draft: mutable Draft&, stop: bool) -> void error[Failure]:
    draft <- try apply(draft, stop)

def main() -> i32:
    draft: mutable Draft = Draft{count: 0}
    success = catch run(&draft, false):
        _:
            true
        error failure:
            false
    return 1 if not success or draft.count != 11
    catch run(&draft, true):
        _:
            2
        error failure:
            0 if draft.count == 12 else 3
`)
}

func TestLmutFallibleTupleManifest(t *testing.T) {
	expectRunsAtO0AndO2(t, `error Failure:
    Stop

struct Draft:
    count: mutable i64

def increment(a: lmut Draft, b: lmut Draft) -> void error[Failure]:
    a.count <- a.count + 1
    b.count <- b.count + 2

def check() -> i32 error[Failure]:
    a: mutable Draft = Draft{count: 3}
    b: mutable Draft = Draft{count: 4}
    a, b <- try increment(a, b)
    0 if a.count == 4 and b.count == 6 else 1

def main() -> i32:
    catch check():
        code:
            code
        error failure:
            2
`)
}

func TestLmutFallibleLocal(t *testing.T) {
	expectRunsAtO0AndO2(t, `error Failure:
    Stop

struct Draft:
    count: mutable i64

def add(draft: lmut Draft, stop: bool) -> void error[Failure]:
    draft.count <- draft.count + 1
    raise Failure.Stop if stop

def apply(stop: bool) -> i64 error[Failure]:
    draft: mutable Draft = Draft{count: 4}
    draft <- try add(draft, stop)
    draft.count

def main() -> i32:
    first = catch apply(false):
        value:
            value
        error failure:
            0
    return 1 if first != 5
    catch apply(true):
        _:
            2
        error failure:
            0 if failure == Failure.Stop else 3
`)
}

func TestLmutChainedBuiltinManifest(t *testing.T) {
	expectRunsAtO0AndO2(t, `def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    values: mutable darray[u8] = []
    values <- values.push(1).push(2).push(3)
    return 1 if values.count != 3
    0 if values[0] == 1 and values[1] == 2 and values[2] == 3 else 2
`)
}
