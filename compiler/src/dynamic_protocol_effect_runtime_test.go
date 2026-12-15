package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"elisacore/src/backend"
)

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

func TestDynamicProtocolBindsGenericHandlers(t *testing.T) {
	const source = `
effect Ask[T]:
    def pick(value: T) -> T

handler static Identity[T]() for Ask[T]:
    def pick(value: T) -> T:
        resume value

handler static Override[T](chosen: T) for Ask[T]:
    def pick(value: T) -> T:
        resume chosen

protocol Reader:
    def read(self: Self&) -> i64 can[Ask[i64], Ask[i32]]

struct Cell:
    value: i64

impl Reader for Cell:
    def read(self: Self&) -> i64 can[Ask[i64], Ask[i32]]:
        Ask[i64].pick(self.value) + Ask[i32].pick(7).i64()

def run(reader: dyn Reader) -> i64:
    can Ask[i64] with Identity():
        can Ask[i32] with Override(18.i32()):
            return reader.read()

@test
def instantiated_handlers() -> void:
    cell = Cell{value: 24}
    can Abort.Panic:
        if run(dyn Reader(&cell)) != 42:
            panic("generic handler callback used the wrong instance")
`
	runSingleTestProgramExpectOK(t, "instantiated_handlers", source, "generic protocol handler dispatch failed")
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

func TestDynamicProtocolResumesAndCancelsNativeMethod(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Checkpoint:
    def visit(code: i64) -> i64

protocol Reader:
    def read(self: Self&) -> i64 can Checkpoint

struct Tracked:
    log: mutable i64&
    mark: i64

def __drop__(self: Tracked) -> void:
    self.log[0] <- self.log[0] * 10 + self.mark

impl Reader for Tracked:
    def read(self: Self&) -> i64 can Checkpoint:
        Checkpoint.visit(self.mark) + self.mark

handler static Stop() for Checkpoint:
    def visit(code: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::cancel(move rest)
        code

handler static ContinueRun() for Checkpoint:
    def visit(code: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::resume(move rest, code + 10)

def consume(reader: owned dyn Reader) -> i64 can Checkpoint:
    reader.read() can Checkpoint

def cancel_case(log: mutable i64&) -> i64:
    item = Tracked{log: log, mark: 3}
    reader = dyn Reader(move item)
    can Checkpoint with Stop():
        return consume(move reader)

def resume_case(log: mutable i64&) -> i64:
    item = Tracked{log: log, mark: 7}
    reader = dyn Reader(move item)
    can Checkpoint with ContinueRun():
        return consume(move reader)

def main() -> i64:
    trace: mutable i64 = 0
    cancelled = cancel_case(&trace)
    return 1 if cancelled != 3 or trace != 3
    resumed = resume_case(&trace)
    return 2 if resumed != 24
    0 if trace == 37 else 3
`
	runResumableProtocolFixture(t, source)
}

func TestDynamicProtocolSuspendsWithHiddenState(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Checkpoint:
    def visit(code: i64) -> i64

protocol Reader:
    type State
    def read(self: Self&) -> State can Checkpoint
    def unpack(self: Self&, state: State) -> i64 can Checkpoint

struct Tracked:
    log: mutable i64&
    mark: i64

def __drop__(self: Tracked) -> void:
    self.log[0] <- self.log[0] * 10 + self.mark

impl Reader for Tracked:
    type State = i64

    def read(self: Self&) -> i64 can Checkpoint:
        Checkpoint.visit(self.mark)

    def unpack(self: Self&, state: i64) -> i64 can Checkpoint:
        Checkpoint.visit(state) - 10 + self.mark

struct SmallTracked:
    log: mutable i64&
    mark: i64

def __drop__(self: SmallTracked) -> void:
    self.log[0] <- self.log[0] * 10 + self.mark

impl Reader for SmallTracked:
    type State = i32

    def read(self: Self&) -> i32 can Checkpoint:
        Checkpoint.visit(self.mark).i32()

    def unpack(self: Self&, state: i32) -> i64 can Checkpoint:
        Checkpoint.visit(state.i64()) - 10 + self.mark

handler static Stop() for Checkpoint:
    def visit(code: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::cancel(move rest)
        code

handler static ContinueRun() for Checkpoint:
    def visit(code: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::resume(move rest, code + 10)

def consume(reader: owned dyn Reader) -> i64 can Checkpoint:
    state = reader.read() can Checkpoint
    reader.unpack(state) can Checkpoint

def cancel_case(log: mutable i64&) -> i64:
    item = Tracked{log: log, mark: 3}
    reader = dyn Reader(move item)
    can Checkpoint with Stop():
        return consume(move reader)

def resume_case(log: mutable i64&) -> i64:
    item = SmallTracked{log: log, mark: 7}
    reader = dyn Reader(move item)
    can Checkpoint with ContinueRun():
        return consume(move reader)

def main() -> i64:
    trace: mutable i64 = 0
    cancelled = cancel_case(&trace)
    return 1 if cancelled != 3 or trace != 3
    resumed = resume_case(&trace)
    return 2 if resumed != 24
    0 if trace == 37 else 3
`
	runResumableProtocolFixture(t, source)
}

func TestDynamicProtocolSuspendsInHeterogeneousCollection(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Inspect:
    def visit(value: i64) -> i64

protocol Reader:
    type State
    def read(self: Self&) -> State can Inspect
    def unpack(self: Self&, state: State) -> i64 can Inspect

struct Wide:
    value: i64

struct Narrow:
    value: i32

impl Reader for Wide:
    type State = i64
    def read(self: Self&) -> i64 can Inspect:
        Inspect.visit(self.value)
    def unpack(self: Self&, state: i64) -> i64 can Inspect:
        Inspect.visit(state)

impl Reader for Narrow:
    type State = i32
    def read(self: Self&) -> i32 can Inspect:
        Inspect.visit(self.value.i64()).i32()
    def unpack(self: Self&, state: i32) -> i64 can Inspect:
        Inspect.visit(state.i64())

handler static ContinueRun() for Inspect:
    def visit(value: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::resume(move rest, value + 1)

def sum(readers: darray[dyn Reader]&) -> i64 can Inspect:
    for reader in readers |total: i64 = 0| -> total:
        state = reader.read() can Inspect
        total <- total + (reader.unpack(state) can Inspect)

def inspect(readers: darray[dyn Reader]&) -> i64:
    can Inspect with ContinueRun():
        return sum(readers)

def main() -> i64:
    wide = Wide{value: 13}
    narrow = Narrow{value: 25}
    readers: darray[dyn Reader] = [dyn Reader(&wide), dyn Reader(&narrow)]
    0 if inspect(&readers) == 42 else 1
`
	runResumableProtocolFixture(t, source)
}

func TestDynamicProtocolInfersAssociatedTypeInUniformCall(t *testing.T) {
	const source = `
protocol Reader:
    type State
    def read(self: Self&) -> State

struct Wide:
    value: i64

struct Narrow:
    value: i32

impl Reader for Wide:
    type State = i64
    def read(self: Self&) -> i64:
        self.value

impl Reader for Narrow:
    type State = i32
    def read(self: Self&) -> i32:
        self.value

def obtain[T](reader: dyn Reader[T]) -> T:
    reader.read()

def main() -> i32:
    large = Wide{value: 29}
    small = Narrow{value: 13}
    wide: dyn Reader[i64] = dyn Reader(&large)
    narrow: dyn Reader[i32] = dyn Reader(&small)
    wide_value = obtain[i64](wide)
    narrow_value = narrow.obtain()
    0 if wide_value + narrow_value.i64() == 42 else 1
`
	runResumableProtocolFixture(t, source)
}

func TestDynamicProtocolCancelsOwningCollectionDrain(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Inspect:
    def visit(value: i64) -> i64

handler static ContinueRun(stop: bool) for Inspect:
    def visit(value: i64, rest: Effects::Resume[i64, i64]) -> i64:
        if stop:
            Effects::cancel(move rest)
            return value
        Effects::resume(move rest, value + 1)

protocol Reader:
    def read(self: Self&) -> i64 can Inspect

struct First:
    log: mutable i64&
    value: i64

struct Second:
    log: mutable i64&
    value: i64

def __drop__(self: First) -> void:
    self.log[0] <- self.log[0] + 1

def __drop__(self: Second) -> void:
    self.log[0] <- self.log[0] + 10

impl Reader for First:
    def read(self: Self&) -> i64 can Inspect:
        Inspect.visit(self.value)

impl Reader for Second:
    def read(self: Self&) -> i64 can Inspect:
        Inspect.visit(self.value)

def run(log: mutable i64&, stop: bool) -> i64:
    first = First{log: log, value: 29}
    second = Second{log: log, value: 13}
    left = dyn Reader(move first)
    right = dyn Reader(move second)
    readers: darray[owned dyn Reader] = [move left, move right]
    can Inspect with ContinueRun(stop):
        return consume_all(move readers)

def consume_all(readers: darray[owned dyn Reader]) -> i64 can Inspect:
    for reader in move readers |total: i64 = 0| -> total:
        total <- total + (reader.read() can Inspect)

def main() -> i32:
    log: mutable i64 = 0
    result = run(&log, false)
    return 1 if result != 44 or log != 11
    cancelled: mutable i64 = 0
    code = run(&cancelled, true)
    0 if code == 29 and cancelled == 11 else 2
`
	runResumableProtocolFixture(t, source)
}

func TestDynamicProtocolDropsUnmovedTupleParts(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Observe:
    def visit(value: i64) -> i64

handler static Cancel() for Observe:
    def visit(value: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::cancel(move rest)
        value

protocol Reader:
    def read(self: Self&) -> i64

struct Item:
    log: mutable i64&
    value: i64

def __drop__(item: Item) -> void:
    item.log[0] <- item.log[0] * 10 + item.value

impl Reader for Item:
    def read(self: Self&) -> i64:
        self.value

def consume(reader: owned dyn Reader) -> i64:
    reader.read()

def take_pair(pair: (first: owned dyn Reader, second: owned dyn Reader)) -> i64:
    right = move pair.second
    right.read()

def run(log: mutable i64&, mode: i64) -> i64:
    first = dyn Reader(move Item{log: log, value: 2})
    second = dyn Reader(move Item{log: log, value: 5})
    held: (first: owned dyn Reader, second: owned dyn Reader) = (move first, move second)
    if mode == 0:
        return take_pair(move held)
    left, right = move held
    left.read() + right.read()

def suspend_with_tail(log: mutable i64&) -> i64 can Observe:
    first = dyn Reader(move Item{log: log, value: 2})
    second = dyn Reader(move Item{log: log, value: 5})
    held = ((move first, 0), move second)
    value = consume(move held[0][0])
    Observe.visit(value)

def cancel_with_tail(log: mutable i64&) -> i64:
    can Observe with Cancel():
        return suspend_with_tail(log)

def main() -> i32:
    transferred: mutable i64 = 0
    return 1 if run(&transferred, 0) != 5 or transferred != 52
    destructured: mutable i64 = 0
    return 2 if run(&destructured, 1) != 7 or destructured != 52
    cancelled: mutable i64 = 0
    0 if cancel_with_tail(&cancelled) == 2 and cancelled == 25 else 3
`
	runResumableProtocolFixture(t, source)
	bare := strings.Replace(source, "left, right = move held", "left, right = held", 1)
	path := filepath.Join(t.TempDir(), "copied_protocol_tuple.elisa")
	if err := os.WriteFile(path, []byte(bare), 0600); err != nil {
		t.Fatal(err)
	}
	if diagnostics, accepted := analyzeResumableFixture(t, path, nil); accepted || !strings.Contains(diagnostics, "must be moved explicitly before tuple destructuring") {
		t.Fatalf("expected tuple destructuring to require a move, accepted=%v:\n%s", accepted, diagnostics)
	}
}

func TestDynamicProtocolDropsUnmovedRecordFields(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Observe:
    def visit(value: i64) -> i64

handler static Cancel() for Observe:
    def visit(value: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::cancel(move rest)
        value

protocol Reader:
    def read(self: Self&) -> i64

struct Item:
    log: mutable i64&
    value: i64

def __drop__(item: Item) -> void:
    item.log[0] <- item.log[0] * 10 + item.value

impl Reader for Item:
    def read(self: Self&) -> i64:
        self.value

def consume(reader: owned dyn Reader) -> i64:
    reader.read()

struct Holding:
    first: owned dyn Reader
    second: owned dyn Reader

def run(log: mutable i64&) -> i64 can Observe:
    first = dyn Reader(move Item{log: log, value: 2})
    second = dyn Reader(move Item{log: log, value: 5})
    held = Holding{first: move first, second: move second}
    value = consume(move held.first)
    Observe.visit(value)

def cancel(log: mutable i64&) -> i64:
    can Observe with Cancel():
        return run(log)

def bind(log: mutable i64&, use_move_as: bool) -> i64:
    first = dyn Reader(move Item{log: log, value: 2})
    second = dyn Reader(move Item{log: log, value: 5})
    held = Holding{first: move first, second: move second}
    if use_move_as:
        move held as {first: left}
        return left.read()
    let {first: first_reader} = move held
    first_reader.read()

def main() -> i32:
    log: mutable i64 = 0
    value = cancel(&log)
    return 1 if value != 2 or log != 25
    destructured: mutable i64 = 0
    return 2 if bind(&destructured, false) != 2 or destructured != 52
    moved: mutable i64 = 0
    0 if bind(&moved, true) == 2 and moved == 52 else 3
`
	runResumableProtocolFixture(t, source)
	generic := strings.NewReplacer(
		"struct Holding:", "struct Holding[Value]:",
		"first: owned dyn Reader", "first: Value",
		"second: owned dyn Reader", "second: Value",
		"Holding{", "Holding[owned dyn Reader]{",
	).Replace(source)
	runResumableProtocolFixture(t, generic)
	bare := strings.Replace(source, "let {first: first_reader} = move held", "let {first: first_reader} = held", 1)
	path := filepath.Join(t.TempDir(), "copied_protocol_record.elisa")
	if err := os.WriteFile(path, []byte(bare), 0600); err != nil {
		t.Fatal(err)
	}
	if diagnostics, accepted := analyzeResumableFixture(t, path, nil); accepted || !strings.Contains(diagnostics, "must be moved explicitly before record destructuring") {
		t.Fatalf("expected record destructuring to require a move, accepted=%v:\n%s", accepted, diagnostics)
	}
}

func runResumableProtocolFixture(t *testing.T, source string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "resumable_protocol.elisa")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, level := range []backend.OptimizationLevel{backend.OptimizationLevel0, backend.OptimizationLevel2} {
		if diagnostics, accepted := analyzeResumableFixture(t, path, &level); !accepted {
			t.Fatalf("native protocol suspension at %v failed:\n%s", level, diagnostics)
		}
	}
}

func TestDynamicProtocolMixesSynchronousAndSuspendingCallbacks(t *testing.T) {
	const source = `include "std:effects.elisa"

effect Checkpoint:
    def visit(value: i64) -> i64

effect Adjust:
    def apply(value: i64) -> i64

handler static ContinueRun() for Checkpoint:
    def visit(value: i64, rest: Effects::Resume[i64, i64]) -> i64:
        Effects::resume(move rest, value + 10)

handler static Offset(amount: i64) for Adjust:
    def apply(value: i64) -> i64:
        resume value + amount

protocol Reader:
    def read(self: Self&) -> i64 can[Checkpoint, Adjust]

struct Cell:
    value: i64

impl Reader for Cell:
    def read(self: Self&) -> i64 can[Checkpoint, Adjust]:
        before = Adjust.apply(self.value)
        reply = Checkpoint.visit(before)
        Adjust.apply(reply)

def consume(reader: dyn Reader, offset: i64) -> i64 can Checkpoint:
    can Adjust with Offset(offset):
        return reader.read() can Checkpoint

def run(value: i64, offset: i64) -> i64:
    cell = Cell{value: value}
    reader = dyn Reader(&cell)
    can Checkpoint with ContinueRun():
        return consume(reader, offset)

def main() -> i32:
    0 if run(22, 5) == 42 and run(3, 4) == 21 else 1
`
	runResumableProtocolFixture(t, source)
}
