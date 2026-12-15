package main

import "testing"

// A default belongs to the function that declares it, so the names in it mean what they mean in
// that function's module: a caller needs no access to them, and cannot replace them by declaring
// the same names itself.
func TestDefaultReadsPrivateNamesWhereDeclared(t *testing.T) {
	t.Parallel()
	expectRunsAtO0AndO2(t, `error Problem:
    Odd

const STEP: i64 = 9

module Far:
    const STEP: i64 = 4

    private:
        const HIDDEN: i64 = 3

        const enum Kind of i64:
            High = 5

        def helper() -> i64:
            6

        def twice(value: i64) -> i64:
            value * 2

    public:
        def step(value: i64, less: i64 = STEP) -> i64 error[Problem]:
            raise Problem.Odd if value == 0
            value - less

        def computed(value: i64, less: i64 = STEP * HIDDEN if HIDDEN > 1 else 0) -> i64:
            value - less

        def by_path(value: i64, less: i64 = Far::HIDDEN) -> i64:
            value - less

        def by_enum(value: i64, less: i64 = Kind.High.i64()) -> i64:
            value - less

        def by_call(value: i64, less: i64 = helper()) -> i64:
            value - less

        def by_function(value: i64, change: fn(i64) -> i64 = twice) -> i64:
            change(value)

        def by_lambda(value: i64, change: fn(i64) -> i64 = fn(STEP: i64) -> i64 => STEP + HIDDEN) -> i64:
            change(value)

        def generic[T](value: T, less: i64 = HIDDEN) -> i64:
            less

        def inside() -> i64:
            computed(50)

module Near:
    const STEP: i64 = 8
    public:
        def call() -> i64:
            try Far::step(50) else 90

def caught() -> i64:
    catch Far::step(value: 50):
        ok: ok
        Problem.Odd: 80

def shadowed() -> i64:
    STEP: i64 = 20
    HIDDEN: i64 = 30
    Far::computed(50) + STEP + HIDDEN

def main() -> i32:
    return 1 if (try Far::step(value: 50) else 90) != 46
    return 2 if caught() != 46
    return 3 if Near::call() != 46
    return 4 if Far::computed(50) != 38 or Far::inside() != 38
    return 5 if shadowed() != 88
    return 6 if Far::by_path(50) != 47
    return 7 if Far::by_enum(50) != 45
    return 8 if Far::by_call(50) != 44
    return 9 if Far::by_function(50) != 100
    return 10 if Far::by_lambda(50) != 53
    return 11 if Far::generic(true) != 3
    return 12 if STEP != 9
    0
`)
}

// Reading a default with its own module's access rights gives the caller none.
func TestPrivateNameOfDefaultStaysPrivateToCallers(t *testing.T) {
	t.Parallel()
	expectAliasProgramRefused(t, `module Far:
    private:
        const HIDDEN: i64 = 3
    public:
        def step(value: i64, less: i64 = HIDDEN) -> i64:
            value - less

def main() -> i32:
    (Far::step(50) + Far::step(50, Far::HIDDEN)).i32()
`, `"Far.HIDDEN" is private to module "Far"`)
}
