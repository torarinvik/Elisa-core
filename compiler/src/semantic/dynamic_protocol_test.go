package semantic

import (
	"strings"
	"testing"
)

func TestDynamicProtocolRejectsInvalidBorrows(t *testing.T) {
	const header = `protocol Reader:
    def read(self: Self&) -> i32
struct Cell:
    value: i32
impl Reader for Cell:
    def read(self: Self&) -> i32:
        self.value
struct Other:
    value: i32
`
	for _, test := range []struct{ name, body, want string }{
		{"escape", "dyn Reader(&cell)", "function-local storage"},
		{"value", "dyn Reader(cell)", "requires a non-null reference"},
		{"missing", "dyn Reader(&other)", "no concrete implementation"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := header + `def invalid() -> dyn Reader:
    cell = Cell{value: 1}
    other = Other{value: 2}
    ` + test.body + "\n"
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "borrow.elisa", source)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), test.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestDynamicProtocolVisibility(t *testing.T) {
	const declarations = `module Library:
    private:
        protocol Reader:
            def read(self: Self&) -> i64
    public:
        struct Fixed:
            value: i64
        impl Reader for Fixed:
            def read(self: Self&) -> i64:
                self.value
        def read_local(fixed: Fixed&) -> i64:
            reader = dyn Reader(fixed)
            reader.read()
`
	inside := declarations + `def read() -> i64:
    fixed = Library::Fixed{value: 42}
    Library::read_local(&fixed)
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "public-use.elisa", inside, AnalyzeOptions{})
	if len(result.Errors()) != 0 {
		t.Fatal(result.Errors())
	}
	for _, outside := range []string{
		`def read(fixed: Library::Fixed&) -> i64:
    reader = dyn Library::Reader(fixed)
    reader.read()
`,
		`def read(reader: dyn Library::Reader) -> i64:
    reader.read()
`,
	} {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "private-use.elisa", declarations+outside)
		if !strings.Contains(strings.Join(result.Errors(), "\n"), "\"Library.Reader\" is private to module \"Library\"") {
			t.Fatal(result.Errors())
		}
	}
}

func TestDynamicProtocolRetainsPermissionRow(t *testing.T) {
	source := `protocol Reader:
    def read(self: Self&) -> i32 can[Unsafe.PointerCast]
def read_through(reader: dyn Reader) -> i32:
    reader.read()
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "authority.elisa", source, AnalyzeOptions{EnforceUnsafePermissions: true})
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "Unsafe.PointerCast") {
		t.Fatalf("missing unsafe diagnostic: %v, warnings %v", result.Errors(), result.Warnings())
	}
}

func TestDynamicProtocolAssociatedStateIdentity(t *testing.T) {
	const header = `protocol Expert:
    type State
    def start(self: Self&) -> State
    def advance(self: Self&, previous: State) -> State

struct Count:
    value: i32
struct Counter:
    step: i32
impl Expert for Counter:
    type State = Count
    def start(self: Self&) -> Count:
        Count{value: 0}
    def advance(self: Self&, previous: Count) -> Count:
        Count{value: previous.value + self.step}

def run(expert: dyn Expert[Count]) -> i32:
    state = expert.start()
    expert.advance(state).value

struct Distance:
    value: i32
struct Walker:
    step: i32
impl Expert for Walker:
    type State = Distance
    def start(self: Self&) -> Distance:
        Distance{value: 0}
    def advance(self: Self&, previous: Distance) -> Distance:
        Distance{value: previous.value + self.step}
`
	const valid = `def main() -> i32:
    counter = Counter{step: 42}
    run(dyn Expert(&counter))
`
	analyzeFunctionAnalysisTestSource(t, "counter.elisa", header+valid)
	const invalid = `def main() -> i32:
    walker = Walker{step: 42}
    run(dyn Expert(&walker))
`
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "mismatch.elisa", header+invalid)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "expects dyn Expert[Count], got dyn Expert[Distance]") {
		t.Fatalf("expected state mismatch: %v", result.Errors())
	}
}

func TestDynamicProtocolAliasExclusivity(t *testing.T) {
	const prelude = `
protocol Scorer:
    def score(self: Self&) -> i32
struct Offset:
    amount: i32
impl Scorer for Offset:
    def score(self: Self&) -> i32:
        self.amount
def relay(s: dyn Scorer) -> dyn Scorer:
    s
def pack_ref(x: Offset&) -> dyn Scorer:
    dyn Scorer(x)
def replace(x: mutable Offset&) -> void:
    x <- Offset{amount: 4}
def update(x: mutable Offset&, s: dyn Scorer) -> i32:
    x <- Offset{amount: 9}
    s.score()
def test(flag: bool) -> i32 can[Memory.Allocate, Abort.Panic]:
    left: mutable Offset = Offset{amount: 1}
    right: mutable Offset = Offset{amount: 2}
`
	for name, body := range map[string]string{
		"loop_push":        "    items: mutable darray[dyn Scorer] = []\n    for index in 0..<2:\n        items.push(dyn Scorer(&left))\n    replace(&left)\n    items[0].score()",
		"loop_break":       "    items: mutable darray[dyn Scorer] = []\n    for index in 0..<2:\n        if flag:\n            items.push(dyn Scorer(&left))\n            break\n    replace(&left)\n    items[0].score() if flag else 0",
		"conditional_push": "    items: mutable darray[dyn Scorer] = []\n    if flag:\n        items.push(dyn Scorer(&left))\n    replace(&left)\n    items[0].score() if flag else 0",
		"push":             "    items: mutable darray[dyn Scorer] = []\n    items.push(dyn Scorer(&left))\n    items.push(dyn Scorer(&right))\n    replace(&left)\n    items[0].score()",
		"push_other":       "    items: mutable darray[dyn Scorer] = []\n    items.push(dyn Scorer(&right))\n    replace(&left)\n    items[0].score()",
		"collection":       "    items = [dyn Scorer(&right), dyn Scorer(&left)]\n    replace(&left)\n    items[1].score()",
		"pack":             "    update(&left, pack_ref(&left))",
		"pack_live":        "    s = pack_ref(&left)\n    replace(&left)\n    s.score()",
		"live":             "    s = relay(dyn Scorer(&left))\n    replace(&left)\n    s.score()",
		"direct":           "    update(&left, dyn Scorer(&left))",
		"local":            "    s = dyn Scorer(&left)\n    update(&left, s)",
		"copy":             "    s = dyn Scorer(&left)\n    copy = s\n    update(&left, copy)",
		"helper":           "    s = relay(dyn Scorer(&left))\n    update(&left, s)",
		"conditional":      "    s = dyn Scorer(&right) if flag else dyn Scorer(&left)\n    update(&left, s)",
		"separate":         "    s = dyn Scorer(&right)\n    update(&left, s)",
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, name+".elisa", prelude+body+"\n", AnalyzeOptions{EnforceUnsafePermissions: true})
			if strings.Contains(allDiagnostics(result), "mutable alias requires") != (name != "separate" && name != "push_other") {
				t.Fatalf("unexpected alias diagnostics: %v", allDiagnostics(result))
			}
		})
	}
}

func TestDynamicProtocolIndexedReturn(t *testing.T) {
	const source = `
protocol Scorer:
    def score(self: Self&) -> i32
struct Offset:
    amount: i32
impl Scorer for Offset:
    def score(self: Self&) -> i32:
        self.amount
def pick(source: Offset&, index: usize) -> dyn Scorer:
    local = Offset{amount: 2}
    items = [dyn Scorer(source), dyn Scorer(&local)]
    items[`
	for _, slot := range []string{"0", "1", "index"} {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "pick.elisa", source+slot+"]\n", AnalyzeOptions{})
		if diagnostics := allDiagnostics(result); (slot == "0" && diagnostics != "") || (slot != "0" && !strings.Contains(diagnostics, "it dangles")) {
			t.Fatalf("slot %s: unexpected diagnostics: %s", slot, diagnostics)
		}
	}
}

func TestDynamicProtocolHiddenState(t *testing.T) {
	const header = `protocol Expert:
    type State
    def start(self: Self&) -> State
    def advance(self: Self&, previous: State) -> State

def run(left: dyn Expert, right: dyn Expert) -> void:
    state = left.start()
`
	analyzeFunctionAnalysisTestSource(t, "hidden.elisa", header+"    next_state = left.advance(state)\n")
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "crossed.elisa", header+"    next_state = right.advance(state)\n")
	errors := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errors, "left.State") || !strings.Contains(errors, "right.State") {
		t.Fatal(errors)
	}
}

func TestDynamicProtocolLocalOpening(t *testing.T) {
	const source = `protocol Expert:
    type State
    def start(self: Self&) -> State
    def advance(self: Self&, previous: State) -> State

def run(left: dyn Expert, right: dyn Expert) -> void:
    first = left
    second = right
    state = first.start()
    next_state = first.advance(state)
`
	analyzeFunctionAnalysisTestSource(t, "local.elisa", source)
	crossed := strings.Replace(source, "first.advance", "second.advance", 1)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "crossed.elisa", crossed)
	errors := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errors, "first.State") || !strings.Contains(errors, "second.State") {
		t.Fatal(errors)
	}
	mutable := strings.Replace(source, "first = left", "first: mutable dyn Expert = left", 1)
	result = analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "mutable.elisa", mutable)
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "immutable dyn Expert binding") {
		t.Fatal(errors)
	}
}

func TestDynamicProtocolHiddenSuccessOwner(t *testing.T) {
	const source = `error Failure:
    Empty
protocol Expert:
    type State
    def start(self: Self&) -> State error[Failure]
    def read(self: Self&, state: State) -> i32

def run(left: dyn Expert, right: dyn Expert) -> i32:
    catch left.start():
        state: left.read(state)
        Failure.Empty: -1
`
	analyzeFunctionAnalysisTestSource(t, "success.elisa", source)
	crossed := strings.Replace(source, "left.read(state)", "right.read(state)", 1)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "crossed.elisa", crossed)
	errors := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errors, "left.State") || !strings.Contains(errors, "right.State") {
		t.Fatal(errors)
	}
}

func TestDynamicProtocolExclusiveReceiver(t *testing.T) {
	const header = `protocol Counter:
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

def test() -> i32:
`
	const local = "    cell: mutable Cell = Cell{value: 38}\n"
	const pack = "    counter = dyn Counter(&cell)\n"
	const use = "    update(counter)\n"
	for _, tc := range []struct{ name, body, want string }{
		{"valid", local + pack + use, ""},
		{"readonly", "    cell = Cell{value: 38}\n" + pack + use, "requires a mutable receiver"},
		{"overlap", local + pack + "    second = dyn Counter(&cell)\n    update(second) + update(counter)\n", "mutable alias requires"},
		{"independent", local + pack + "    other: mutable Cell = Cell{value: 2}\n    second = dyn Counter(&other)\n    update(second) + update(counter)\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, tc.name+".elisa", header+tc.body, AnalyzeOptions{EnforceUnsafePermissions: true})
			if (tc.want == "" && len(result.Errors()) != 0) || (tc.want != "" && !strings.Contains(allDiagnostics(result), tc.want)) {
				t.Fatal(allDiagnostics(result))
			}
		})
	}
}

func TestDynamicProtocolOwnedBoundaries(t *testing.T) {
	const header = `protocol Reader:
    def read(self: Self&) -> i64
struct Tracked:
    log: mutable i64&
    mark: i64
def __drop__(self: Tracked) -> void:
    self.log[0] <- self.mark
impl Reader for Tracked:
    def read(self: Self&) -> i64:
        self.mark
def consume(reader: owned dyn Reader) -> i64:
    reader.read()
`
	for _, test := range []struct{ name, body, want string }{
		{"borrow_as_owner", "def wrong(reader: dyn Reader) -> i64:\n    consume(reader)", "owned dyn Reader"},
		{"owner_as_borrow", "def wrong(reader: owned dyn Reader) -> dyn Reader:\n    move reader", "dyn Reader"},
		{"use_after_move", "def wrong(reader: owned dyn Reader) -> i64:\n    first = consume(move reader)\n    first + reader.read()", "consumed"},
		{"source_after_move", "def wrong(tracked: Tracked) -> i64:\n    reader = dyn Reader(move tracked)\n    tracked.mark", "consumed"},
		{"escape", "def wrong(tracked: Tracked) -> owned dyn Reader:\n    dyn Reader(move tracked)", "function-local storage"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "owned.elisa", header+test.body+"\n")
			if !strings.Contains(strings.Join(result.Errors(), "\n"), test.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestDynamicProtocolOwnedRegionBoundaries(t *testing.T) {
	const header = `protocol Reader:
    def read(self: Self&) -> i64
struct Fixed:
    value: i64
impl Reader for Fixed:
    def read(self: Self&) -> i64:
        self.value

`
	for _, test := range []struct{ name, body, want string }{
		{"local_region", `def make(value: i64) -> owned dyn Reader can[Memory.Allocate, Abort.Panic]:
    region local(1024)
    dyn Reader(move new[local] Fixed{value: value})
`, "region dependency facts include local region"},
		{"missing_return_region", `def make[@r](owner: i64& @r, value: i64) -> owned dyn Reader can[Memory.Allocate, Abort.Panic]:
    dyn Reader(move new[r] Fixed{value: value})
`, "annotate the return type with @r"},
		{"borrowed_wrapper_erases_region", `def make[@r](owner: i64& @r, value: i64) -> dyn Reader @r can[Memory.Allocate, Abort.Panic]:
    fixed: Fixed& @r = new[r] Fixed{value: value}
    dyn Reader(fixed)

def forward[@r](owner: i64& @r) -> dyn Reader can[Memory.Allocate, Abort.Panic]:
    reader = make(owner, 42)
    reader
`, "annotate the return type with @r"},
		{"existing_reference", `def make[@r](owner: i64& @r, value: i64) -> owned dyn Reader @r can[Memory.Allocate, Abort.Panic]:
    existing: Fixed& @r = new[r] Fixed{value: value}
    dyn Reader(move existing)
`, "requires a plain record or a concrete drop type"},
		{"destroyed_region", `def main() -> i32 can[Memory.Allocate, Abort.Panic, Memory.Release]:
    region local(1024)
    reader = dyn Reader(move new[local] Fixed{value: 42})
    destroy local
    0 if reader.read() == 42 else 1
`, "region dependency facts were invalidated"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "owned_region.elisa", header+test.body)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), test.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestDynamicProtocolCallsRequireTheirInstalledHandler(t *testing.T) {
	const declarations = `
effect Adjust:
    def apply(value: i64) -> i64
handler static Immediate() for Adjust:
    def apply(value: i64) -> i64:
        resume value + 1
struct Adjustment:
    amount: i64
handler static Adding(delta: i64) for Adjust:
    def apply(value: i64) -> i64:
        resume value + delta
handler static Capturing(delta: mutable Adjustment&) for Adjust:
    def apply(value: i64) -> i64:
        resume value + delta.amount
protocol Reader:
    def read(self: Self&) -> i64 can[Adjust]
def consume(reader: dyn Reader) -> i64 can[Adjust]:
    can Adjust:
        return reader.read()
`
	for _, test := range []struct{ name, output, body, want string }{
		{"missing", "i64", "    consume(reader)\n", "requires an installed handler for Adjust.apply"},
		{"shadowed", "i64", "    delta: mutable Adjustment = Adjustment{amount: 3}\n    can Adjust with Immediate():\n        can Adjust with Capturing(&delta):\n            return consume(reader)\n", "the installed handler for Adjust.apply cannot supply"},
		{"escaping_closure", "fn() -> i64", "    can Adjust with Adding(3):\n        return fn() => consume(reader)\n", "requires an installed handler for Adjust.apply"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := declarations + "def check(reader: dyn Reader) -> " + test.output + ":\n" + test.body
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "effect.elisa", source)
			if !strings.Contains(strings.Join(result.Errors(), "\n"), test.want) {
				t.Fatal(result.Errors())
			}
		})
	}
}

func TestDynamicProtocolRejectsViewRetentionThroughAggregate(t *testing.T) {
	const source = `
protocol Capture:
    def keep(self: Self&, input: view[u8]) -> void can[Global.Write]

struct Cell:
    tag: u8

struct Capsule:
    data: view[u8]

global mutable saved: Capsule? = null

def retain(input: Capsule) -> void can[Global.Write]:
    can Global.Write:
        saved <- input

impl Capture for Cell:
    def keep(self: Self&, input: view[u8]) -> void can[Global.Write]:
        retain(Capsule{data: input}) can Global.Write

def call(capture: dyn Capture) -> void can[Global.Write]:
    local: u8[1] = [42]
    capture.keep(local[0:1]) can Global.Write
`
	result := analyzeTreeTestSourceWithSemanticErrors(t, "dynamic_aggregate_view_escape.elisa", source)
	if diagnostics := strings.Join(result.Errors(), "\n"); !strings.Contains(diagnostics, "protocol method may retain a borrowed view argument beyond the call") {
		t.Fatalf("expected a borrow retention diagnostic, got:\n%s", diagnostics)
	}
}

func TestDynamicProtocolBindsAssociatedViewElement(t *testing.T) {
	const source = `
protocol Reader:
    type Item
    def first(self: Self&, items: view[Item]) -> Item can Abort.Panic

def generic_read[T](reader: dyn Reader[T], items: view[T]) -> T can Abort.Panic:
    reader.first(items) can Abort.Panic

def read(reader: dyn Reader[u8], correct: view[u8], wrong: view[u16]) -> u8 can Abort.Panic:
    reader.first(correct)
    reader.first(wrong)
`
	result := analyzeTreeTestSourceWithSemanticErrors(t, "dynamic_associated_view.elisa", source)
	errors := result.Errors()
	if len(errors) != 1 || !strings.Contains(errors[0], "expects view[u8], got view[u16]") {
		t.Fatalf("expected only the mismatched view to be refused, got: %v", errors)
	}
}

func TestDynamicProtocolExclusiveRegistrySlice(t *testing.T) {
	const source = `
protocol Counter:
    def increment(self: mutable Self&) -> void
struct Count:
    value: mutable i32
impl Counter for Count:
    def increment(self: mutable Self&) -> void:
        self.value <- self.value + 1
def run(items: mutable view[dyn Counter]) -> void can Abort.Panic:
    items[0].increment()
def both(items: view[dyn Counter], others: view[dyn Counter]) -> void:
    pass
def also(items: mutable view[dyn Counter], extra: mutable Count&) -> void:
    extra.value <- 0
effect Advance:
    def step() -> void
handler static Selected(items: view[dyn Counter]) for Advance:
    def step() -> void:
        items[0].increment()
def advance() -> void can[Advance]:
    Advance.step()
def test() -> void can Abort.Panic:
    left: mutable Count = Count{value: 1}
    right: mutable Count = Count{value: 2}
    items: mutable array[dyn Counter, 2] = [dyn Counter(&left), dyn Counter(&right)]
    `
	for _, call := range []string{
		"run(items[:])",
		"selected = items[:]\n    run(selected)",
		"can Advance with Selected(items[:]):\n        advance()",
	} {
		t.Run(call, func(t *testing.T) {
			analyzeFunctionAnalysisTestSource(t, "registry.elisa", source+call+"\n")
		})
	}
	for _, call := range []string{
		"both(items[:], items[:])", "also(items[:], &left)", "also(items[:], &right)",
		"selected = items[:]\n    both(selected, items[:])",
		"selected = items[:]\n    also(selected, &left)",
	} {
		t.Run(call, func(t *testing.T) {
			program := source + call + "\n"
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "registry.elisa", program)
			if !strings.Contains(allDiagnostics(result), "mutable alias requires") {
				t.Fatalf("expected alias rejection: %v", allDiagnostics(result))
			}
		})
	}
}
