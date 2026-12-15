package main

import "testing"

func TestDynamicProtocolDistinguishesQualifiedEffects(t *testing.T) {
	const source = `
module Zulu:
    public:
        effect Transform:
            def apply(value: i64) -> i64

module Alpha:
    public:
        effect Transform:
            def apply(value: i64) -> i64

handler static AddThree() for Zulu::Transform:
    def apply(value: i64) -> i64:
        resume value + 3

handler static Double() for Alpha::Transform:
    def apply(value: i64) -> i64:
        resume value * 2

protocol Reader:
    def read(self: Self&) -> i64 can[Zulu::Transform, Alpha::Transform]

struct Cell:
    value: i64

impl Reader for Cell:
    def read(self: Self&) -> i64 can[Alpha::Transform, Zulu::Transform]:
        Alpha::Transform.apply(Zulu::Transform.apply(self.value))

struct ZuluCell:
    value: i64

impl Reader for ZuluCell:
    def read(self: Self&) -> i64 can[Zulu::Transform]:
        Zulu::Transform.apply(self.value)

def read(reader: dyn Reader) -> i64:
    can Zulu::Transform with AddThree():
        can Alpha::Transform with Double():
            return reader.read()

@test
def qualified_callbacks() -> void:
    cell = Cell{value: 7}
    reader: dyn Reader = dyn Reader(&cell)
    zulu = ZuluCell{value: 7}
    can Abort.Panic:
        if read(dyn Reader(&zulu)) != 10:
            panic("the narrowed effect row received the wrong callback")
        if read(reader) != 20:
            panic("two effects with the same local name shared a callback")
`
	runSingleTestProgramExpectOK(t, "qualified_callbacks", source, "qualified dynamic effect dispatch failed")
}

func TestDynamicProtocolDistinguishesEffectInstantiations(t *testing.T) {
	const source = `
effect Adjust[T]:
    def apply(value: T) -> T

handler static Wide(amount: i64) for Adjust[i64]:
    def apply(value: i64) -> i64:
        resume value + amount

handler static Narrow() for Adjust[i32]:
    def apply(value: i32) -> i32:
        resume value * 2

protocol Reader:
    def read(self: Self&) -> i64 can[Adjust[i64], Adjust[i32]]

struct Cell:
    value: i64

impl Reader for Cell:
    def read(self: Self&) -> i64 can[Adjust[i64], Adjust[i32]]:
        Adjust[i64].apply(self.value) + Adjust[i32].apply(4).i64()

def consume(reader: dyn Reader) -> i64 can[Adjust[i64], Adjust[i32]]:
    reader.read() can [Adjust[i64], Adjust[i32]]

def run() -> i64:
    cell = Cell{value: 24}
    reader = dyn Reader(&cell)
    can Adjust[i64] with Wide(10):
        can Adjust[i32] with Narrow():
            return consume(reader) can [Adjust[i64], Adjust[i32]]

@test
def instantiated_callbacks() -> void:
    can Abort.Panic:
        if run() != 42:
            panic("generic effect instantiations shared the wrong callback")
`
	runSingleTestProgramExpectOK(t, "instantiated_callbacks", source, "generic dynamic effect dispatch failed")
}

func TestDynamicProtocolPassesBorrowToEffect(t *testing.T) {
	const source = `
struct Entry:
    value: i64

effect Inspect:
    def amount(entry: Entry&) -> i64

handler static AddOffset(offset: i64) for Inspect:
    def amount(entry: Entry&) -> i64:
        resume entry.value + offset

protocol Reader:
    def read(self: Self&) -> i64 can[Inspect]

impl Reader for Entry:
    def read(self: Self&) -> i64 can[Inspect]:
        Inspect.amount(self)

def with_offset(reader: dyn Reader, offset: i64) -> i64:
    can Inspect with AddOffset(offset):
        return reader.read()

@test
def reads_borrowed_argument() -> void:
    entry = Entry{value: 30}
    reader = dyn Reader(&entry)
    can Abort.Panic, Inspect:
        if with_offset(reader, 5) != 35 or with_offset(reader, 2) != 32:
            panic("borrowed operation lost its receiver")
`
	runSingleTestProgramExpectOK(t, "reads_borrowed_argument", source, "dynamic callback lost a shared argument")
}

// Compile each side from declarations alone. The caller cannot see the concrete
// implementations or their distinct layouts for the hidden associated type.
