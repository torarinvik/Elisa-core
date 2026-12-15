package main

import "testing"

// docs/119 §2.2: a name bound by an `is` test may shadow an outer local. The name is
// visible where the test is known to have matched: in the guarded branch and on the right
// of an `and`. Everywhere else the outer local `held` keeps its value, 9. Functions that
// return two digits return `what the test's scope saw * 10 + held`.
const conditionBindingShadowingBody = `
enum Shape:
    Circle(i64)
    Square(i64)
    Dot

enum Tree:
    Leaf(i64)
    Node(Tree, Tree)

struct Pair:
    left: i64
    right: i64

def require(actual: i64, expected: i64) -> void can[Abort.Panic]:
    if actual != expected:
        panic("outer local was overwritten")

def digit(flag: bool) -> i64:
    1 if flag else 0

def pair(left: i64, right: i64) -> Pair:
    Pair{left: left, right: right}

def circle(radius: i64) -> Shape:
    Shape.Circle(radius)

def below(value: i64, limit: i64) -> Shape:
    return Shape.Circle(value) if value < limit else Shape.Dot

def present_below(value: i64, limit: i64) -> i64?:
    return value if value < limit else null

def shapes() -> darray[Shape]:
    [Shape.Circle(1), Shape.Dot, Shape.Circle(2)]

# Values: nothing sees the bound name.

def value_enum(shape: Shape) -> i64:
    held: i64 = 9
    matched: bool = shape is Shape.Circle(held)
    held * 10 + digit(matched)

def value_struct(point: Pair) -> i64:
    held: i64 = 9
    matched: bool = point is Pair(left: held, right: 2)
    held * 10 + digit(matched)

def value_optional(value: i64?) -> i64:
    held: i64 = 9
    matched: bool = value is held
    held * 10 + digit(matched)

def value_not(shape: Shape) -> i64:
    held: i64 = 9
    matched: bool = not (shape is Shape.Circle(held))
    held * 10 + digit(matched)

def value_or(shape: Shape, limit: i64) -> i64:
    held: i64 = 9
    matched: bool = shape is Shape.Square(held) or held < limit
    held * 10 + digit(matched)

def value_and(shape: Shape, limit: i64) -> i64:
    held: i64 = 9
    matched: bool = shape is Shape.Circle(held) and held < limit
    held * 10 + digit(matched)

def value_mutable(shape: Shape) -> i64:
    held: mutable i64 = 9
    matched: bool = shape is Shape.Circle(held)
    held <- held + 1
    held * 10 + digit(matched)

def combine(matched: bool, other: i64) -> i64:
    other * 10 + digit(matched)

def argument(shape: Shape) -> i64:
    held: i64 = 9
    combine(shape is Shape.Circle(held), held) * 10 + held

@test
def values() -> void:
    can Abort.Panic:
        require(value_enum(Shape.Circle(1)), 91)
        require(value_enum(Shape.Dot), 90)
        require(value_struct(pair(1, 2)), 91)
        require(value_struct(pair(1, 3)), 90)
        require(value_optional(1), 91)
        require(value_optional(null), 90)
        require(value_not(Shape.Circle(1)), 90)
        require(value_not(Shape.Dot), 91)
        require(value_or(Shape.Square(1), 5), 91)
        require(value_or(Shape.Square(1), 10), 91)
        require(value_or(Shape.Dot, 5), 90)
        require(value_and(Shape.Circle(1), 5), 90)
        require(value_and(Shape.Circle(11), 10), 91)
        require(value_mutable(Shape.Circle(1)), 101)
        require(argument(Shape.Circle(1)), 919)

# Conditions: the guarded branch sees a name only if every way in bound it.

def if_not(shape: Shape) -> i64:
    held: i64 = 9
    if not (shape is Shape.Circle(held)):
        return held
    held + 1

def if_flag_or(shape: Shape, flag: bool) -> i64:
    held: i64 = 9
    seen: i64 = held if flag or shape is Shape.Circle(held) else 0
    seen * 10 + held

def if_or_reads_outer(shape: Shape, wanted: i64) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if shape is Shape.Circle(held) or held == wanted:
        seen <- held
    seen * 10 + held

def if_both_bind(left: Shape, right: Pair) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if left is Shape.Circle(held) or right is Pair(left: held, right: 2):
        seen <- held
    seen * 10 + held

def if_either_chain(left: Shape, right: Shape, limit: i64) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if (left is Shape.Circle(held) and held < limit) or (right is Shape.Circle(held) and held > limit):
        seen <- held
    seen * 10 + held

def if_and(shape: Shape, limit: i64) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if shape is Shape.Circle(held) and held < limit:
        seen <- held
    seen * 10 + held

def if_outer_then_bound(shape: Shape, limit: i64) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if held < limit and shape is Shape.Circle(held):
        seen <- held
    seen * 10 + held

def if_and_not(left: Shape, right: Shape) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if left is Shape.Circle(held) and not (right is Shape.Circle(held)):
        seen <- held
    seen * 10 + held

def if_and_alternative(left: Shape, right: Pair, flag: bool) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if left is Shape.Circle(held) and (right is Pair(left: held, right: 2) or flag):
        seen <- held
    seen * 10 + held

def if_tests_outer() -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if circle(held + 1) is Shape.Circle(held):
        seen <- held
    seen * 10 + held

def if_optional(value: i64?, flag: bool) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if flag or value is held:
        seen <- held
    if not (value is held):
        seen <- held + 1
    seen * 10 + held

def return_if_not(shape: Shape) -> i64:
    held: i64 = 9
    return held if not (shape is Shape.Circle(held))
    held + 1

def asserted(shape: Shape, flag: bool) -> i64:
    held: i64 = 9
    assert shape is Shape.Circle(held) and held < 5
    assert flag or shape is Shape.Circle(held)
    held

@test
def conditions() -> void:
    can Abort.Panic:
        require(if_not(Shape.Circle(1)), 10)
        require(if_not(Shape.Dot), 9)
        require(if_flag_or(Shape.Circle(1), false), 99)
        require(if_flag_or(Shape.Dot, true), 99)
        require(if_flag_or(Shape.Dot, false), 9)
        require(if_or_reads_outer(Shape.Circle(1), 0), 99)
        require(if_or_reads_outer(Shape.Dot, 9), 99)
        require(if_both_bind(Shape.Circle(1), pair(4, 2)), 19)
        require(if_both_bind(Shape.Dot, pair(4, 2)), 49)
        require(if_both_bind(Shape.Dot, pair(4, 3)), 9)
        require(if_either_chain(Shape.Circle(1), Shape.Circle(8), 5), 19)
        require(if_either_chain(Shape.Circle(6), Shape.Circle(8), 5), 89)
        require(if_either_chain(Shape.Circle(6), Shape.Circle(2), 5), 9)
        require(if_and(Shape.Circle(1), 5), 19)
        require(if_and(Shape.Circle(7), 5), 9)
        require(if_outer_then_bound(Shape.Circle(1), 10), 19)
        require(if_outer_then_bound(Shape.Circle(1), 5), 9)
        require(if_and_not(Shape.Circle(1), Shape.Dot), 19)
        require(if_and_not(Shape.Circle(1), Shape.Circle(2)), 9)
        require(if_and_alternative(Shape.Circle(1), pair(5, 2), false), 19)
        require(if_and_alternative(Shape.Circle(1), pair(5, 3), true), 19)
        require(if_tests_outer(), 109)
        require(if_optional(1, false), 99)
        require(if_optional(null, false), 109)
        require(return_if_not(Shape.Circle(1)), 10)
        require(asserted(Shape.Circle(1), false), 9)

# Conditional expressions.

def ternary(shape: Shape) -> i64:
    held: i64 = 9
    seen: i64 = held + 1 if shape is Shape.Circle(held) else held
    seen * 10 + held

def ternary_not(shape: Shape) -> i64:
    held: i64 = 9
    seen: i64 = held if not (shape is Shape.Circle(held)) else held + 1
    seen * 10 + held

def ternary_tests_outer() -> i64:
    held: i64 = 9
    seen: i64 = held if circle(held + 1) is Shape.Circle(held) else 0
    seen * 10 + held

@test
def conditional_expressions() -> void:
    can Abort.Panic:
        require(ternary(Shape.Circle(1)), 29)
        require(ternary(Shape.Dot), 99)
        require(ternary_not(Shape.Circle(1)), 109)
        require(ternary_not(Shape.Dot), 99)
        require(ternary_tests_outer(), 109)

# Loops: each round evaluates the tested value with the outer local.

def while_bound(count: i64) -> i64:
    held: i64 = 9
    index: mutable i64 = 0
    seen: mutable i64 = 0
    while below(held + index, 9 + count) is Shape.Circle(held) and held < 11:
        seen <- seen + held
        index <- index + 1
    seen * 10 + held

def while_optional(count: i64) -> i64:
    held: i64 = 9
    index: mutable i64 = 0
    seen: mutable i64 = 0
    while present_below(held + index, 9 + count) is held:
        seen <- seen + held
        index <- index + 1
    seen * 10 + held

def while_not(count: i64) -> i64:
    held: i64 = 9
    index: mutable i64 = 0
    seen: mutable i64 = 0
    while not (below(count, index) is Shape.Circle(held)):
        seen <- seen + held
        index <- index + 1
    seen * 10 + held

def while_or(count: i64) -> i64:
    held: i64 = 9
    index: mutable i64 = 0
    seen: mutable i64 = 0
    while index < 1 or below(index, count) is Shape.Circle(held):
        seen <- seen + held
        index <- index + 1
    seen * 10 + held

def for_filter(flag: bool) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    for shape in shapes() if flag or shape is Shape.Circle(held):
        seen <- seen + held
    seen * 10 + held

def for_where() -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    for shape in shapes() where shape is Shape.Circle(held):
        seen <- seen + held
    for shape in shapes() if shape is Shape.Circle(held) and held > 1:
        seen <- seen + held
    seen * 10 + held

@test
def loops() -> void:
    can Abort.Panic:
        require(while_bound(2), 199)
        require(while_bound(5), 199)
        require(while_optional(2), 199)
        require(while_not(2), 279)
        require(while_or(3), 279)
        require(for_filter(false), 189)
        require(for_filter(true), 279)
        require(for_where(), 59)

def total(counts: darray[i64]) -> i64:
    sum: mutable i64 = 0
    for count in counts:
        sum <- sum + count
    sum

def filter_bound() -> i64:
    held: i64 = 9
    seen: darray[i64] = [held for shape in shapes() if shape is Shape.Circle(held) and held > 1]
    total(seen) * 10 + held

def filter_not() -> i64:
    held: i64 = 9
    seen: darray[i64] = [held for shape in shapes() if not (shape is Shape.Circle(held))]
    total(seen) * 10 + held

def filter_or(flag: bool) -> i64:
    held: i64 = 9
    seen: darray[i64] = [held for shape in shapes() if flag or shape is Shape.Circle(held)]
    total(seen) * 10 + held

def element_value() -> i64:
    held: i64 = 9
    seen: darray[i64] = [digit(shape is Shape.Circle(held)) + held for shape in shapes()]
    total(seen) * 10 + held

def query() -> i64:
    held: i64 = 9
    found: bool = any shape in shapes() where shape is Shape.Circle(held): held > 1
    held * 10 + digit(found)

@test
def comprehensions() -> void:
    can Abort.Panic:
        require(filter_bound(), 29)
        require(filter_not(), 99)
        require(filter_or(false), 189)
        require(filter_or(true), 279)
        require(element_value(), 299)
        require(query(), 91)

# Nested blocks, and statements that bind into the block they stand in.

def nested_block(shape: Shape) -> i64:
    held: i64 = 9
    inner: i64 =
        matched: bool = shape is Shape.Circle(held)
        held * 2 if matched else held
    inner * 10 + held

def nested_branch(left: Shape, right: Shape) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if left is Shape.Circle(held):
        matched: bool = right is Shape.Circle(held)
        seen <- held * 10 + digit(matched)
    seen * 10 + held

def moved(shape: Shape) -> i64:
    held: i64 = 9
    seen: mutable i64 = 0
    if true:
        move shape as Shape.Circle(held)
        seen <- held
    seen * 10 + held

def expected(shape: Shape) -> i64 can[Abort.Panic]:
    held: i64 = 9
    seen: mutable i64 = 0
    if true:
        expect let Shape.Circle(held) = shape
        seen <- held
    seen * 10 + held

@test
def nested_blocks() -> void:
    can Abort.Panic:
        require(nested_block(Shape.Circle(1)), 189)
        require(nested_branch(Shape.Circle(1), Shape.Circle(2)), 119)
        require(moved(Shape.Circle(1)), 19)
        require(expected(Shape.Circle(1)), 19)

# Recursive enums: the shadowing name has the type of the value under test.

def leaf_value(tree: Tree) -> i64:
    return value if tree is Tree.Leaf(value)
    0

@test
def recursive_enums() -> void:
    can Abort.Panic:
        region memory:
            tree: Tree = new Tree.Node(new Tree.Leaf(3), new Tree.Leaf(4))
            other: Tree = new Tree.Leaf(5)
            child: Tree = new Tree.Leaf(7)
            seen: mutable i64 = 0
            if tree is Tree.Node(tree, _):
                seen <- leaf_value(tree)
            require(seen, 3)
            require(digit(tree is Tree.Node(_, _)), 1)
            if other is Tree.Node(child, _) or tree is Tree.Node(_, child):
                seen <- leaf_value(child)
            require(seen, 4)
            matched: bool = tree is Tree.Node(child, _)
            require(digit(matched), 1)
            require(leaf_value(child), 7)
`

func TestConditionBindingsLeaveOuterLocalsAlone(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			exit, stdout, stderr := runStressProgram(t, "condition_binding_shadowing", conditionBindingShadowingBody, level)
			assertAllPassed(t, exit, stdout, stderr,
				"values", "conditions", "conditional_expressions", "loops", "comprehensions", "nested_blocks", "recursive_enums")
		})
	}
}
