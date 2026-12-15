package main

import "testing"

// docs/119 §2.2: a pattern binding may shadow an outer name. The outer local keeps its
// value after the arm, in the arm's guard fallthrough and in every later arm. Each
// function below returns `arm value * 10 + held`, where `held` is the outer local 9.
const matchArmShadowingBody = `
enum Shape:
    Circle(i64)
    Box(i64, i64)
    Dot

enum Wrapped:
    Plain(Shape)

enum Tree:
    Leaf(value: i64)
    Node(child: Tree, weight: i64)

struct Point:
    x: i64
    y: i64

error Problem:
    Plain
    Bad(i64)

def require(actual: i64, expected: i64) -> void can[Abort.Panic]:
    if actual != expected:
        panic("a match arm changed an outer local")

def optional_value(second: i64?) -> i64:
    held: i64 = 9
    chosen: i64 = match second:
        null: 0
        held: held + 4
    chosen * 10 + held

def optional_statement(second: i64?) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match second:
        null:
            total <- held
        held:
            total <- held + 4
    total * 10 + held

def optional_other_type(second: i32?) -> i64:
    held: i64 = 9
    chosen: i64 = match second:
        null: 0
        held: held.i64() + 4
    chosen * 10 + held

def optional_parameter(held: i64, second: i64?) -> i64:
    chosen: i64 = match second:
        null: 0
        held: held + 4
    chosen * 10 + held

def optional_guards(second: i64?) -> i64:
    held: i64 = 9
    chosen: i64 = match second:
        held if held > 5: held
        other if held == 9: other + held
        _: held
    chosen * 10 + held

def mutable_outer(second: i64?) -> i64:
    held: mutable i64 = 9
    for step in 0..<3:
        match second:
            null:
                held <- held + 100
            held:
                _ = held
        held <- held + 1
    held

@test
def optional_arms() -> void:
    can Abort.Panic:
        require(optional_value(1), 59)
        require(optional_value(null), 9)
        require(optional_statement(1), 59)
        require(optional_statement(null), 99)
        require(optional_other_type(1), 59)
        require(optional_parameter(9, 1), 59)
        require(optional_guards(6), 69)
        require(optional_guards(1), 109)
        require(optional_guards(null), 99)
        require(mutable_outer(1), 12)
        require(mutable_outer(null), 312)

def payload_value(shape: Shape) -> i64:
    held: i64 = 9
    chosen: i64 = match shape:
        Shape.Circle(held): held + 4
        Shape.Box(held, other): held + other
        Shape.Dot: held
    chosen * 10 + held

def payload_statement(shape: Shape) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match shape:
        Shape.Circle(held):
            total <- held + 4
        Shape.Box(held, other):
            total <- held + other
        Shape.Dot:
            total <- held
    total * 10 + held

def payload_guards(shape: Shape) -> i64:
    held: i64 = 9
    chosen: i64 = match shape:
        Shape.Circle(held) if held > 5: held
        Shape.Circle(other) if held == 9: other + held
        _: held
    chosen * 10 + held

def payload_alternatives(shape: Shape) -> i64:
    held: i64 = 9
    chosen: i64 = match Wrapped.Plain(shape):
        Wrapped.Plain(Shape.Circle(held) | Shape.Box(_, held)): held + 4
        _: held
    chosen * 10 + held

def payload_alternatives_other_type(shape: Shape) -> i64:
    held: i32 = 9
    chosen: i64 = match Wrapped.Plain(shape):
        Wrapped.Plain(Shape.Circle(held) | Shape.Box(_, held)): held + 4
        _: held.i64()
    chosen * 10 + held.i64()

def scrutinee_name(held: Shape) -> i64:
    first: i64 = match held:
        Shape.Circle(held): held + 4
        _: 0
    second: i64 = match held:
        Shape.Circle(held): held
        _: 7
    first * 10 + second

@test
def enum_payload_arms() -> void:
    can Abort.Panic:
        require(payload_value(Shape.Circle(1)), 59)
        require(payload_value(Shape.Box(1, 2)), 39)
        require(payload_value(Shape.Dot), 99)
        require(payload_statement(Shape.Circle(1)), 59)
        require(payload_statement(Shape.Box(1, 2)), 39)
        require(payload_statement(Shape.Dot), 99)
        require(payload_guards(Shape.Circle(6)), 69)
        require(payload_guards(Shape.Circle(1)), 109)
        require(payload_guards(Shape.Dot), 99)
        require(payload_alternatives(Shape.Circle(1)), 59)
        require(payload_alternatives(Shape.Box(5, 1)), 59)
        require(payload_alternatives(Shape.Dot), 99)
        require(payload_alternatives_other_type(Shape.Circle(1)), 59)
        require(payload_alternatives_other_type(Shape.Box(5, 1)), 59)
        require(payload_alternatives_other_type(Shape.Dot), 99)
        require(scrutinee_name(Shape.Circle(1)), 51)
        require(scrutinee_name(Shape.Dot), 7)

def packed_value(tree: Tree) -> i64:
    held: i64 = 9
    chosen: i64 = match tree:
        Tree.Leaf(held): held + 4
        Tree.Node(_, held): held
    chosen * 10 + held

def packed_statement(tree: Tree) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match tree:
        Tree.Leaf(held):
            total <- held + 4
        Tree.Node(_, held):
            total <- held
    total * 10 + held

@test
def packed_enum_arms() -> void:
    can Memory.Allocate, Memory.Release, Abort.Panic:
        leaf: Tree = new Tree.Leaf(1)
        node: Tree = new Tree.Node(leaf, 2)
        require(packed_value(leaf), 59)
        require(packed_value(node), 29)
        require(packed_statement(leaf), 59)
        require(packed_statement(node), 29)

def point_value(point: Point) -> i64:
    held: i64 = 9
    chosen: i64 = match point:
        Point(x: 1, y: held): held + 4
        Point(x: held, y: 2): held
        _: held
    chosen * 10 + held

def point_statement(point: Point) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match point:
        Point(x: 1, y: held):
            total <- held + 4
        _:
            total <- held
    total * 10 + held

def tuple_value(left: i64, right: i64) -> i64:
    held: i64 = 9
    chosen: i64 = match left, right:
        1, held: held + 4
        held, 2: held
        _: held
    chosen * 10 + held

def tuple_statement(left: i64, right: i64) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match left, right:
        1, held:
            total <- held + 4
        _:
            total <- held
    total * 10 + held

def sequence_statement(items: view[i64]) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match items:
        [held]:
            total <- held + 4
        [_, held]:
            total <- held
        _:
            total <- held
    total * 10 + held

@test
def aggregate_arms() -> void:
    can Abort.Panic:
        require(point_value(Point{x: 1, y: 1}), 59)
        require(point_value(Point{x: 3, y: 2}), 39)
        require(point_value(Point{x: 3, y: 3}), 99)
        require(point_statement(Point{x: 1, y: 1}), 59)
        require(point_statement(Point{x: 3, y: 1}), 99)
        require(tuple_value(1, 1), 59)
        require(tuple_value(3, 2), 39)
        require(tuple_value(3, 3), 99)
        require(tuple_statement(1, 1), 59)
        require(tuple_statement(3, 1), 99)
        items: i64[3] = [1, 2, 3]
        require(sequence_statement(items[0..<1]), 59)
        require(sequence_statement(items[0..<2]), 29)
        require(sequence_statement(items[0..<3]), 99)

def nested_optionals(first: i64?, second: i64?) -> i64:
    held: i64 = 9
    chosen: i64 = match first:
        null: 0
        held:
            inner: i64 = match second:
                null: 0
                held: held * 2
            inner * 10 + held
    chosen * 10 + held

def nested_payloads(shape: Shape) -> i64:
    held: i64 = 9
    total: mutable i64 = 0
    match shape:
        Shape.Box(held, other):
            match Shape.Circle(other):
                Shape.Circle(held):
                    total <- held * 20
                _:
                    total <- 0
            total <- total + held
        _:
            total <- 0
    total * 10 + held

@test
def nested_arms() -> void:
    can Abort.Panic:
        require(nested_optionals(3, 4), 839)
        require(nested_optionals(3, null), 39)
        require(nested_payloads(Shape.Box(3, 4)), 839)

def attempt(mode: i64) -> i64 error[Problem]:
    if mode == 0:
        raise Problem.Plain
    if mode == 1:
        raise Problem.Bad(1)
    mode

def catch_value(mode: i64) -> i64:
    held: i64 = 9
    chosen: i64 = catch attempt(mode):
        held: held + 4
        Problem.Plain: held
        Problem.Bad(held): held + 2
    chosen * 10 + held

def catch_guards(mode: i64) -> i64:
    held: i64 = 9
    chosen: i64 = catch attempt(mode):
        held: held + 4
        Problem.Bad(held) if held > 5: 0
        Problem.Bad(other) if held == 9: other + held
        error held: 7
    chosen * 10 + held

def match_in_catch(mode: i64, second: i64?) -> i64:
    held: i64 = 9
    chosen: i64 = catch attempt(mode):
        held:
            inner: i64 = match second:
                null: 0
                held: held * 2
            inner * 10 + held
        error held: 7
    chosen * 10 + held

@test
def catch_arms() -> void:
    can Abort.Panic:
        require(catch_value(2), 69)
        require(catch_value(0), 99)
        require(catch_value(1), 39)
        require(catch_guards(2), 69)
        require(catch_guards(1), 109)
        require(catch_guards(0), 79)
        require(match_in_catch(3, 4), 839)
        require(match_in_catch(0, 4), 79)
`

func TestMatchArmBindingsLeaveOuterLocalsAlone(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			exit, stdout, stderr := runStressProgram(t, "match_arm_shadowing", matchArmShadowingBody, level)
			assertAllPassed(t, exit, stdout, stderr,
				"optional_arms", "enum_payload_arms", "packed_enum_arms", "aggregate_arms", "nested_arms", "catch_arms")
		})
	}
}
