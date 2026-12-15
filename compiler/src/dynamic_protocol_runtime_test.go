package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"elisacore/src/backend"
)

// Declaration order deliberately differs from implementation order. A caller
// with only the existential must handle both the error tag and the reply.
func TestDynamicProtocolRecordAndErrorDispatch(t *testing.T) {
	const source = `
effect Adjust:
    def amount(value: i32) -> i32 error[Failure]
handler static AddAmount(amount: i32) for Adjust:
    def amount(value: i32) -> i32 error[Failure]:
        raise Failure.Refused if value == 0
        resume value + amount
struct Request:
    amount: i32
struct Reply:
    result: i32
error Failure:
    Refused
protocol Provider:
    def query(self: Self&, request: Request) -> Reply error[Failure] can[Adjust]
    def base(self: Self&) -> i32
struct Offset:
    amount: i32
impl Provider for Offset:
    def base(self: Self&) -> i32:
        self.amount
    def query(self: Self&, request: Request) -> Reply error[Failure] can[Adjust]:
        raise Failure.Refused if request.amount < 0
        Reply{result: self.amount + (try Adjust.amount(request.amount))}

def evaluate(provider: dyn Provider, value: i32) -> i32 can[Adjust]:
    catch provider.query(request: Request{amount: value}):
        reply: reply.result + provider.base()
        Failure.Refused: -1

@test
def provider_dispatch() -> void:
    offset = Offset{amount: 3}
    provider = dyn Provider(&offset)
    can Abort.Panic:
        can Adjust with AddAmount(5):
            if evaluate(provider, 10) != 21:
                panic("incorrect reply")
            if evaluate(provider, -1) != -1:
                panic("missing method refusal")
            if evaluate(provider, 0) != -1:
                panic("missing refusal from the handler callback")
`
	runSingleTestProgramExpectOK(t, "provider_dispatch", source, "dynamic provider failed")
}

func TestDynamicProtocolHiddenDispatch(t *testing.T) {
	const source = `
error Failure:
    Empty
protocol Expert:
    type State
    def start(self: Self&) -> State error[Failure]
    def advance(self: Self&, previous: State) -> State
    def read(self: Self&, state: State) -> i32
struct Small:
    value: i32
impl Expert for Small:
    type State = i32
    def start(self: Self&) -> i32 error[Failure]:
        raise Failure.Empty if self.value == 0
        self.value
    def advance(self: Self&, previous: i32) -> i32:
        previous + self.value
    def read(self: Self&, state: i32) -> i32:
        state
struct Wide:
    first: i32[2]
    middle: i64
    last: i32
struct Large:
    value: i32
impl Expert for Large:
    type State = Wide
    def start(self: Self&) -> Wide error[Failure]:
        Wide{first: [self.value, 1], middle: 0, last: 5}
    def advance(self: Self&, previous: Wide) -> Wide:
        Wide{first: [previous.last, previous.first[1]], middle: 1, last: previous.first[0] + self.value}
    def read(self: Self&, state: Wide) -> i32:
        state.first[0] + state.last + state.first[1]

def run(expert: dyn Expert) -> i32:
    catch expert.start():
        state:
            next_state = expert.advance(state)
            expert.read(next_state)
        Failure.Empty: -1

@test
def hidden_dispatch() -> void:
    small = Small{value: 3}
    large = Large{value: 9}
    empty = Small{value: 0}
    can Abort.Panic:
        if run(dyn Expert(&empty)) != -1:
            panic("wrong error")
        if run(dyn Expert(&small)) != 6:
            panic("wrong scalar")
        if run(dyn Expert(&large)) != 24:
            panic("wrong record")
`
	runSingleTestProgramExpectOK(t, "hidden_dispatch", source, "hidden dispatch failed")
}

func TestDynamicProtocolMutatesBorrowedReceiver(t *testing.T) {
	const source = `
protocol Counter:
    def add(self: mutable Self&, amount: i32) -> void
    def read(self: Self&) -> i32

struct Cell:
    value: mutable i32

impl Counter for Cell:
    def add(self: mutable Self&, amount: i32) -> void:
        self.value <- self.value + amount
    def read(self: Self&) -> i32:
        self.value

def update(counter: dyn Counter) -> i32:
    counter.add(4)
    counter.read()

@test
def exclusive_dispatch() -> void:
    cell: mutable Cell = Cell{value: 38}
    counter = dyn Counter(&cell)
    can Abort.Panic:
        if counter.update() != 42:
            panic("receiver update lost")
        if counter.read() != 42:
            panic("receiver was copied")
`
	runSingleTestProgramExpectOK(t, "exclusive_dispatch", source, "exclusive protocol dispatch failed")
}

func TestDynamicProtocolOwnedTransfer(t *testing.T) {
	const source = `
protocol Reader:
    def read(self: Self&) -> i64
struct Tracked:
    log: mutable i64&
    mark: i64
def __drop__(self: Tracked) -> void:
    self.log[0] <- self.log[0] * 10 + self.mark
impl Reader for Tracked:
    def read(self: Self&) -> i64:
        self.mark

def consume(reader: owned dyn Reader) -> i64:
    reader.read()

def transfer(log: mutable i64&) -> i64:
    tracked = Tracked{log: log, mark: 7}
    reader = dyn Reader(move tracked)
    result = consume(move reader)
    result if log[0] == 7 else -1

def release_local(log: mutable i64&, early: bool) -> i64:
    tracked = Tracked{log: log, mark: 3}
    reader = dyn Reader(move tracked)
    return reader.read() if early
    reader.read() + 1

@test
def owned_transfer() -> void:
    log: mutable i64 = 0
    result = transfer(&log)
    early = release_local(&log, true)
    normal = release_local(&log, false)
    can Abort.Panic:
        if result != 7 or early != 3 or normal != 4 or log != 733:
            panic("incorrect owned receiver cleanup")
`
	runSingleTestProgramExpectOK(t, "owned_transfer", source, "owned protocol transfer failed")
}

func TestDynamicProtocolOwnedRegionReceiver(t *testing.T) {
	const source = `
protocol Reader:
    def read(self: Self&) -> i64
struct Fixed:
    value: i64
impl Reader for Fixed:
    def read(self: Self&) -> i64:
        self.value

def make[@r](owner: i64& @r, value: i64) -> owned dyn Reader @r can[Memory.Allocate, Abort.Panic]:
    dyn Reader(move new[r] Fixed{value: value})

def consume(reader: owned dyn Reader) -> i64:
    reader.read()

@test
def owned_region_receiver() -> void can[Memory.Allocate, Abort.Panic, Memory.Release]:
    region scratch(1024)
    seed: i64& @scratch = new[scratch] 0
    reader: owned dyn Reader @scratch = make(seed, 42)
    result = consume(move reader)
    destroy scratch
    panic("incorrect region-backed receiver") if result != 42
`
	runSingleTestProgramExpectOK(t, "owned_region_receiver", source, "region-backed protocol dispatch failed")
}

func TestDynamicProtocolModuleIdentity(t *testing.T) {
	const source = `
protocol Reader:
    def read(self: Self&) -> i32

struct Fixed:
    value: i32

impl Reader for Fixed:
    def read(self: Self&) -> i32:
        self.value

module Library:
    public:
        protocol Reader:
            def read(self: Self&) -> i64 can[Memory.Allocate]
        struct Fixed:
            value: i64
        impl Reader for Fixed:
            def read(self: Self&) -> i64:
                self.value
        def package(fixed: Fixed&) -> dyn Reader:
            dyn Reader(fixed)

def read_library(reader: dyn Library::Reader) -> i64 can[Memory.Allocate]:
    can Memory.Allocate:
        return reader.read()

@test
def protocol_module_identity() -> void can[Memory.Allocate, Abort.Panic]:
    remote = Library::Fixed{value: 42}
    local = Fixed{value: 17}
    imported = Library::package(&remote)
    qualified: dyn Library::Reader = dyn Library::Reader(&remote)
    ordinary = dyn Reader(&local)
    can Memory.Allocate, Abort.Panic:
        if read_library(imported) != 42 or read_library(qualified) != 42 or ordinary.read() != 17:
            panic("incorrect scoped protocol dispatch")
`
	runSingleTestProgramExpectOK(t, "protocol_module_identity", source, "same-named protocols lost their module identity")
}

func TestDynamicProtocolCallerSelectsHandler(t *testing.T) {
	const source = `
effect Adjust:
    def apply(value: i64) -> i64
    def double(value: i64) -> i64

handler static Add(amount: i64) for Adjust:
    def apply(value: i64) -> i64:
        resume value + amount
    def double(value: i64) -> i64:
        resume value * 2

handler static AddTwenty() for Adjust:
    def apply(value: i64) -> i64:
        resume value + 20
    def double(value: i64) -> i64:
        resume value * 2

handler static AddOnly(amount: i64) for Adjust:
    def apply(value: i64) -> i64:
        resume value + amount

struct Adjustment:
    amount: i64

handler static Borrow(delta: Adjustment&) for Adjust:
    def apply(value: i64) -> i64:
        resume value + delta.amount
    def double(value: i64) -> i64:
        resume value * 2

protocol Reader:
    type State
    def read(self: Self&) -> State can[Adjust]
    def unpack(self: Self&, state: State) -> i64

struct Cell:
    value: i64

struct Fixed:
    value: i64

impl Reader for Cell:
    type State = i64
    def read(self: Self&) -> i64 can[Adjust]:
        Adjust.apply(Adjust.double(self.value))
    def unpack(self: Self&, state: i64) -> i64:
        state

impl Reader for Fixed:
    type State = i64
    def read(self: Self&) -> i64:
        self.value
    def unpack(self: Self&, state: i64) -> i64:
        state

def consume(reader: dyn Reader) -> i64 can[Adjust]:
    can Adjust:
        return reader.unpack(reader.read())

def forward[Tag](reader: dyn Reader, tag: Tag) -> i64 can[Adjust]:
    consume(reader) can Adjust

def with_ten(reader: dyn Reader) -> i64:
    can Adjust with Add(10):
        return reader.forward(0.i32())

def with_twenty(reader: dyn Reader) -> i64:
    can Adjust with AddTwenty():
        return consume(reader)

def with_amount(reader: dyn Reader, amount: i64) -> i64:
    can Adjust with Add(amount):
        return consume(reader)

def with_partial(reader: dyn Reader) -> i64:
    can Adjust with Add(10):
        nested: mutable i64 = 0
        can Adjust with AddOnly(30):
            nested <- consume(reader)
        return nested + consume(reader)

def with_borrow(reader: dyn Reader, delta: Adjustment&) -> i64:
    can Adjust with Borrow(delta):
        return consume(reader)

def total(readers: view[dyn Reader]) -> i64 can[Adjust]:
    can Adjust:
        return consume(readers[0]) + consume(readers[1])

def total_with_ten(readers: view[dyn Reader]) -> i64:
    can Adjust with Add(10):
        return total(readers)

@test
def caller_selected_handler() -> void:
    cell = Cell{value: 32}
    fixed = Fixed{value: 7}
    reader: dyn Reader = dyn Reader(&cell)
    fixed_reader: dyn Reader = dyn Reader(&fixed)
    readers: darray[dyn Reader] = [reader, fixed_reader]
    adjustment = Adjustment{amount: 6}
    can Abort.Panic:
        if total_with_ten(readers[0:2]) != 81:
            panic("a heterogeneous collection lost the caller's handler")
        if with_ten(reader) != 74 or with_twenty(reader) != 84:
            panic("a dynamic package ignored its caller's handler")
        if with_amount(reader, 17) != 81 or with_amount(reader, 3) != 67:
            panic("a dynamic package retained a previous handler capture")
        if with_partial(reader) != 168:
            panic("a partial handler lost its enclosing operation or leaked into it")
        if with_borrow(reader, &adjustment) != 70:
            panic("a dynamic method lost its handler's shared borrow")
        if with_ten(fixed_reader) != 7 or with_twenty(fixed_reader) != 7:
            panic("an implementation that needs fewer effects received an invalid call")
`
	runSingleTestProgramExpectOK(t, "caller_selected_handler", source, "dynamic effect dispatch failed")

	path := filepath.Join(t.TempDir(), "captured_handler.elisa")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	if code := runCLI([]string{"-emit", "llvm", "-O0", path}, &output, &diagnostics); code != 0 {
		t.Fatalf("emit handler IR (%d): %s", code, diagnostics.String())
	}
	for _, name := range []string{"with_amount", "with_borrow"} {
		_, body, found := strings.Cut(output.String(), "define i64 @"+name+"(")
		body, _, _ = strings.Cut(body, "\n}")
		if !found || !strings.Contains(body, "alloca %ElisaCoreLambdaClosure") || strings.Contains(body, "@malloc(") {
			t.Fatalf("%s must use a stack closure: %s", name, body)
		}
	}
}

func TestDynamicProtocolSeparateCompilation(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("native linking requires clang")
	}
	const declarations = `
protocol Reader:
    type State
    def read(self: Self&) -> State can[Adjust]
    def unpack(self: Self&, state: State) -> i64

struct Fixed:
    value: i64
struct Offset:
    value: i64
`
	const provider = `
effect Adjust:
    def scale(fixed: Fixed&) -> i64
    def apply(value: i64) -> i64
` + declarations + `
impl Reader for Fixed:
    type State = i64
    def read(self: Self&) -> i64 can[Adjust]:
        Adjust.apply(Adjust.scale(self))
    def unpack(self: Self&, state: i64) -> i64:
        state
impl Reader for Offset:
    type State = i32
    def read(self: Self&) -> i32:
        self.value.i32()
    def unpack(self: Self&, state: i32) -> i64:
        state.i64()

def select_reader(fixed: Fixed&, offset: Offset&, use_offset: bool) -> dyn Reader:
    dyn Reader(offset) if use_offset else dyn Reader(fixed)
`
	const client = `
effect Adjust:
    def apply(value: i64) -> i64
    def scale(fixed: Fixed&) -> i64

handler static AddOffset(amount: i64) for Adjust:
    def apply(value: i64) -> i64:
        resume value + amount
    def scale(fixed: Fixed&) -> i64:
        resume fixed.value * 2
` + declarations + `
extern select_reader(fixed: Fixed&, offset: Offset&, use_offset: bool) -> dyn Reader

def consume(reader: dyn Reader) -> i64 can[Adjust]:
    reader.unpack(reader.read() can Adjust)

def evaluate(use_offset: bool) -> i64 can[Adjust]:
    fixed = Fixed{value: 32}
    offset = Offset{value: 32}
    reader = select_reader(&fixed, &offset, use_offset)
    can Adjust with AddOffset(10):
        return consume(reader)

def main() -> i32:
    can Adjust with AddOffset(10):
        return 0 if evaluate(false) == 74 and evaluate(true) == 32 else 1
`
	dir := t.TempDir()
	compile := func(t *testing.T, name, source, opt string) string {
		t.Helper()
		path := filepath.Join(dir, name+".elisa")
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		object := filepath.Join(dir, name+".o")
		var stdout, stderr bytes.Buffer
		if status := runCLI([]string{"-emit", "obj", opt, "-o", object, path}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile %s: %s%s", name, &stdout, &stderr)
		}
		return object
	}
	runtimeObject := filepath.Join(dir, "runtime.o")
	var runtimeLog bytes.Buffer
	if err := writeDefaultElisaCoreRuntimeObject(runtimeObject, backend.DefaultPackedLoweringProfile(), "", &runtimeLog); err != nil {
		t.Fatalf("build runtime: %v\n%s", err, &runtimeLog)
	}
	for _, level := range []string{"-O0", "-O2"} {
		t.Run(level, func(t *testing.T) {
			providerObject := compile(t, "provider"+level, provider, level)
			clientObject := compile(t, "client"+level, client, level)
			executable := filepath.Join(dir, "linked"+level)
			if output, err := compileNativeTestExecutable(t, clang, dir, []string{providerObject, clientObject, runtimeObject, "-o", executable}); err != nil {
				t.Fatalf("link: %v\n%s", err, output)
			}
			if output, err := exec.Command(executable).CombinedOutput(); err != nil {
				t.Fatalf("run: %v\n%s", err, output)
			}
		})
	}
}

func TestDynamicProtocolBorrowsViews(t *testing.T) {
	const source = `
protocol Transform:
    def run(self: Self&, input: view[u8], output: mutable view[u8]) -> i64 can[Abort.Panic]

struct Shift:
    amount: u8

impl Transform for Shift:
    def run(self: Self&, input: view[u8], output: mutable view[u8]) -> i64 can[Abort.Panic]:
        return 0 if input.len == 0 or output.len == 0
        output[0] <- input[0] + self.amount
        1

def transform(expert: dyn Transform, input: view[u8], output: mutable view[u8]) -> i64 can[Abort.Panic]:
    expert.run(input, output) can Abort.Panic

@test
def borrowed_views() -> void:
    can Abort.Panic:
        shift = Shift{amount: 9}
        input: u8[1] = [10]
        output: mutable u8[1] = []
        result = transform(dyn Transform(&shift), input[0:1], output[0:1])
        panic("view argument was not borrowed") if result != 1 or output[0] != 19
`
	runSingleTestProgramExpectOK(t, "borrowed_views", source, "views did not survive erased dispatch")
}
