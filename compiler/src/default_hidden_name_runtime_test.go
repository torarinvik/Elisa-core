package main

import "testing"

// A caller's local, parameter or type parameter may carry the name of a top-level declaration that
// a default reads. The default keeps reading the declaration.
func TestDefaultReadsTopLevelNamesTheCallerHides(t *testing.T) {
	t.Parallel()
	expectRunsAtO0AndO2(t, `const STEP: i64 = 4
const ROW: i64[3] = [1, 2, 3]
global TOTAL: i64 = 6

struct Point:
    x: i64
    y: i64

const enum Kind of i64:
    Low = 1
    High = 5

module Far:
    public:
        const DEEP: i64 = 3

def helper(value: i64) -> i64:
    value + 1

def helper(value: bool) -> i64:
    40 if value else 41

def same[T](value: T) -> T:
    value

def twice(value: i64) -> i64:
    value * 2

def step(value: i64, less: i64 = STEP) -> i64:
    value - less

def element(less: i64 = ROW[1]) -> i64:
    less

def total(less: i64 = TOTAL) -> i64:
    less

def kind(which: Kind = Kind.High) -> i64:
    which.i64()

def deep(less: i64 = Far::DEEP) -> i64:
    less

def literal(point: Point = Point{x: STEP, y: 2}) -> i64:
    point.x

def overloaded(less: i64 = helper(true)) -> i64:
    less

def generic(less: i64 = same[i64](STEP) + same(1)) -> i64:
    less

def nested(less: i64 = step(50)) -> i64:
    less

def function(value: i64, change: fn(i64) -> i64 = twice) -> i64:
    change(value)

def closure(change: fn(i64) -> i64 = fn(value: i64) -> i64 => value + STEP) -> i64:
    change(1)

def by_local() -> i64:
    STEP: i64 = 9
    step(50) + STEP

def by_parameters(ROW: i64, TOTAL: bool, Kind: i64, Far: i64, Point: i64) -> i32:
    return 1 if element() != 2
    return 2 if total() != 6
    return 3 if kind() != 5
    return 4 if deep() != 3
    return 5 if literal() != 4
    0

def by_functions(helper: i64, same: i64, step: i64, STEP: bool) -> i32:
    return 1 if overloaded() != 40
    return 2 if generic() != 5
    return 3 if nested() != 46
    return 4 if closure() != 5
    0

def by_function_value() -> i64:
    base: i64 = 5
    twice: fn(i64) -> i64 = fn(value: i64) -> i64 => value + base
    function(10) + twice(1)

def by_type_parameter[Kind](value: Kind) -> i64:
    kind()

def by_array_length[STEP: usize](row: i64[STEP]&) -> i64:
    step(50)

def by_loop_variable() -> i64:
    sum: mutable i64 = 0
    for STEP in 0..<4:
        sum <- sum + step(10)
    sum

def by_outer_local_of_lambda() -> i64:
    STEP: i64 = 70
    change: fn(i64) -> i64 = fn(value: i64) -> i64 => step(value) + STEP
    change(50)

module Near:
    const STEP: i64 = 8
    module Far:
        public:
            const DEEP: i64 = 2
    public:
        def by_module() -> i64:
            step(50) * 10 + deep()

static def static_step(value: i64, less: i64 = STEP) -> i64:
    value - less

static def by_static_local() -> i64:
    STEP: i64 = 7
    static_step(50)

def main() -> i32:
    static assert by_static_local() == 46
    row: i64[3] = [1, 2, 3]
    return 1 if by_local() != 55
    return 10 + by_parameters(1, true, 3, 4, 5) if by_parameters(1, true, 3, 4, 5) != 0
    return 20 + by_functions(1, 2, 3, false) if by_functions(1, 2, 3, false) != 0
    return 30 if by_function_value() != 26
    return 31 if by_type_parameter(true) != 5
    return 32 if by_array_length(row) != 46
    return 33 if by_loop_variable() != 24
    return 34 if by_outer_local_of_lambda() != 116
    return 35 if Near::by_module() != 463
    0
`)
}

// Constructor defaults and struct field defaults are copied into their callers as well.
func TestConstructionDefaultReadsNamesTheCallerHides(t *testing.T) {
	t.Parallel()
	expectRunsAtO0AndO2(t, `const STEP: i64 = 4

struct Point:
    x: i64
    y: i64 = STEP

struct Pair:
    x: i64
    y: i64

def Pair(x: i64, less: i64 = STEP) -> Pair:
    Pair{x: x, y: less}

module Shapes:
    const STEP: i64 = 5
    private:
        const HIDDEN: i64 = 6
    public:
        struct Box:
            x: i64
            y: i64 = STEP * 10 + HIDDEN

module Near:
    const STEP: i64 = 8
    public:
        def field() -> i64:
            point: Point = Point{x: STEP}
            point.y

        def constructor() -> i64:
            pair: Pair = Pair(STEP)
            pair.y

        def other_module() -> i64:
            box: Shapes::Box = Shapes::Box{x: STEP}
            box.y

def field() -> i64:
    STEP: i64 = 9
    point: Point = Point{x: STEP}
    point.y

def constructor() -> i64:
    STEP: i64 = 9
    pair: Pair = Pair(STEP)
    pair.y

def other_module(Shapes: i64) -> i64:
    STEP: i64 = 9
    box: Shapes::Box = Shapes::Box{x: STEP + Shapes}
    box.y

def main() -> i32:
    return 1 if field() != 4
    return 2 if constructor() != 4
    return 3 if other_module(1) != 56
    return 4 if Near::field() != 4
    return 5 if Near::constructor() != 4
    return 6 if Near::other_module() != 56
    0
`)
}

// What the compiler knows about the caller's local says nothing about the declaration: not its
// value, its range, its narrowing or whether it has been initialized.
func TestDefaultTakesNoFactsFromTheCallersLocal(t *testing.T) {
	t.Parallel()
	expectRunsAtO0AndO2(t, `const LIMIT: i64 = 4
global MAYBE: i64? = null

def below(value: i64, limit: i64 = LIMIT) -> i64:
    requires value < limit
    limit - value

def same(value: i64 = LIMIT) -> i64:
    ensure result == value
    value

def absent(value: i64? = MAYBE) -> bool:
    value == null

def smaller_local() -> i64:
    LIMIT: i64 = 1
    below(3) * 10 + LIMIT

def known_result() -> i64:
    LIMIT: i64 = 9
    result_value: i64 = same()
    assert result_value == 4
    assert LIMIT == 9
    result_value

def bounded_parameter(LIMIT: i64) -> i64:
    requires LIMIT > 100
    same() + (1 if LIMIT > 50 else 0)

def narrowed(MAYBE: i64?) -> i64:
    if MAYBE != null:
        return MAYBE if absent() else 0
    0

def uninitialized() -> i64:
    LIMIT: mutable i64
    before: i64 = same()
    LIMIT <- 3
    before + LIMIT

def main() -> i32:
    return 1 if smaller_local() != 11
    return 2 if known_result() != 4
    return 3 if bounded_parameter(101) != 5
    return 4 if narrowed(5) != 5
    return 5 if uninitialized() != 7
    0
`)
	expectAliasProgramRefused(t, `const LIMIT: i64 = 4

def below(value: i64, limit: i64 = LIMIT) -> i64:
    requires value < limit
    limit - value

def main() -> i32:
    LIMIT: i64 = 100
    below(50).i32()
`, `precondition of "below" is violated`)
}
