package semantic

import (
	"strings"
	"testing"
)

// groupCallsProgram has a `start` that hands a local to `walk`, which calls `start` again. The
// two are analysed as one group, so that each is judged by the untouched body of the other.
func groupCallsProgram(declarations, walk string) string {
	return `global region source

struct First:
    line: i64

struct Second:
    line: i64

struct Table:
    rows: mutable darray[i64] = []
    held: mutable darray[dict[i64, i64]&] = []

` + declarations + `
def walk(seen: dict[i64, i64]&, table: lmut Table) -> void:
    can Memory.Allocate, Abort.Panic:
        ` + walk + `
        table <- start(table) if table.rows.len > 100

def start(table: lmut Table) -> void:
    can Memory.Allocate, Abort.Panic:
        seen: mutable dict[i64, i64] = {}
        seen <- seen.put(1, 1)
        table <- walk(seen, table)

def main() -> i64:
    0
`
}

func requireStoreRefusal(t *testing.T, source string, want bool) {
	t.Helper()
	errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "group.elisa", source).Errors(), "\n")
	if refused := strings.Contains(errors, "call may store a value in region"); refused != want || !want && errors != "" {
		t.Fatalf("refused: %v, want %v\n%s", refused, want, errors)
	}
}

// A call of the group leaves out the default of a view that names a region.
func TestCallOfAGroupWithADefaultView(t *testing.T) {
	const note = `def note(purpose: sview @source, seen: dict[i64, i64]&, table: lmut Table, target: sview @source = "", only: bool = false) -> void:
    can Memory.Allocate, Abort.Panic:
        STORE
`
	const call = `table <- note("walk", seen, table)`
	requireStoreRefusal(t, groupCallsProgram(strings.Replace(note, "STORE", "table.rows <- table.rows.push(1)", 1), call), false)
	requireStoreRefusal(t, groupCallsProgram(strings.Replace(note, "STORE", "table.held <- table.held.push(seen)", 1), call), true)
}

// A call can mean one of several functions. It stores what one of them stores, also where it
// stands inside a call that is settled by itself, such as the growth of a list of numbers.
func TestCallOfOneOfSeveralFunctions(t *testing.T) {
	const functions = `def count_of(value: First, seen: dict[i64, i64]&, table: mutable Table&) -> i64:
    can Memory.Allocate, Abort.Panic:
        table.rows.push(value.line)
        2

def count_of(value: Second, seen: dict[i64, i64]&, table: mutable Table&) -> i64:
    can Memory.Allocate, Abort.Panic:
        STORE
        2
`
	for name, walk := range map[string]string{
		"alone":               "counted: i64 = count_of(Second{line: 1}, seen, table)\n        table.rows <- table.rows.push(counted)",
		"inside a push":       "table.rows <- table.rows.push(count_of(Second{line: 1}, seen, table))",
		"inside a local push": "counts: mutable darray[i64] = []\n        counts.push(count_of(Second{line: 1}, seen, table))",
	} {
		t.Run(name, func(t *testing.T) {
			requireStoreRefusal(t, groupCallsProgram(strings.Replace(functions, "STORE", "table.rows.push(3)", 1), walk), false)
			requireStoreRefusal(t, groupCallsProgram(strings.Replace(functions, "STORE", "table.held.push(seen)", 1), walk), true)
		})
	}
}

// The name that `value is name` binds has the type of what the optional value holds.
func TestListOfATestedReference(t *testing.T) {
	const program = `struct Session:
    probe: mutable darray[ELEMENT] = []

struct Context:
    scratch: mutable darray[ELEMENT] = []

def look(session: mutable Session&?, context: mutable Context&) -> void:
    can Memory.Allocate, Abort.Panic:
        if session is current:
            current.probe.extend(context.scratch)
            start(current) if current.probe.len > 100

def start(session: mutable Session&) -> void:
    can Memory.Allocate, Abort.Panic:
        context: mutable Context = Context{}
        look(session, &context)

def main() -> i64:
    0
`
	requireStoreRefusal(t, strings.ReplaceAll(program, "ELEMENT", "u8"), false)
	requireStoreRefusal(t, strings.ReplaceAll(program, "ELEMENT", "dict[i64, i64]"), true)
}

// A reserve is inserted before the loop, and the body is analysed twice since it calls itself.
// That reserve stores nothing in the list it makes room for.
func TestListGrownInALoopOfARecursiveFunction(t *testing.T) {
	const program = `struct Table:
    kept: mutable darray[i64&] = []

def keep(names: darray[i64&], table: lmut Table) -> i64:
    can Memory.Allocate, Abort.Panic:
        table.kept <- table.kept.push(names[0])
        1

def walk(statements: darray[i64&], bound: darray[i64&], table: lmut Table) -> i64:
    can Memory.Allocate, Abort.Panic:
        facts: mutable i64 = 0
        own: mutable i64 = 7
        visible: mutable darray[i64&] = [known for known in bound]
        for statement in statements |ACCUMULATORS|:
            rebind first: i64, table = keep(visible, table)
            facts <- facts + first
            visible.push(PUSHED)
            if facts > 100:
                rebind more: i64, table = walk(statements, bound, table)
                facts <- facts + more
        return facts + own

def main() -> i64:
    0
`
	for _, accumulators := range []string{"facts, visible", "facts, visible, table"} {
		for pushed, refused := range map[string]bool{"statement": false, "&own": true} {
			source := strings.NewReplacer("ACCUMULATORS", accumulators, "PUSHED", pushed).Replace(program)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "loop.elisa", source).Errors(), "\n")
			if found := strings.Contains(errors, "call may store a reference to function-local storage"); found != refused || !refused && errors != "" {
				t.Errorf("%s of |%s| refused: %v, want %v\n%s", pushed, accumulators, found, refused, errors)
			}
		}
	}
}

// A place whose type can hold no borrow keeps nothing of the value it is computed from. An
// address in a number is still followed.
func TestPlaceThatKeepsNoBorrow(t *testing.T) {
	const program = `struct Node:
    length: mutable u32 = 0.u32()
    address: mutable uintptr = 0.uintptr()

struct Session:
    nodes: mutable darray[Node] = []
    rows: mutable darray[usize] = []
    addresses: mutable darray[uintptr] = []
    kept: mutable darray[darray[usize]&] = []

struct Walk:
    open: mutable darray[usize] = []

def commit(walk: Walk&, session: mutable Session&) -> void:
    can Memory.Allocate, Abort.Panic:
        input: darray[usize]& = &walk.open
        STORE
        start(session) if session.rows.count > 100.usize()

def start(session: mutable Session&) -> void:
    can Memory.Allocate, Abort.Panic:
        walk: Walk = Walk{open: [1.usize()]}
        commit(&walk, session)

def main() -> i64:
    0
`
	for store, refused := range map[string]bool{
		"session.nodes[0].length <- input.count.u32()": false,
		"session.rows.push(input.count + input[0])":    false,
		"session.rows.extend(input)":                   false,
		"session.kept.push(input)":                     true,
	} {
		t.Run(store, func(t *testing.T) {
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "place.elisa", strings.Replace(program, "STORE", store, 1)).Errors(), "\n")
			if found := strings.Contains(errors, "call may store"); found != refused || !refused && errors != "" {
				t.Errorf("refused: %v, want %v\n%s", found, refused, errors)
			}
		})
	}
}

// A local record gets numbers of one parameter and is itself built from another one.
func TestNumbersPutInARecordOfAnotherParameter(t *testing.T) {
	const program = `struct Structs:
    rows: mutable darray[usize] = []
    kept: mutable darray[darray[usize]&] = []

struct Walk:
    open: mutable darray[usize] = []

struct Call:
    arguments: darray[usize]
    held: mutable darray[usize] = []
    pairs: mutable darray[(slot: usize, count: usize)] = []

def values_of(argument: usize, walk: mutable Walk&, structs: mutable Structs&) -> darray[usize]:
    can Memory.Allocate, Abort.Panic:
        STORE
        nested: Call = call_of([argument], walk, structs) if argument > 100.usize() else Call{arguments: []}
        [row for row in walk.open if row > nested.held.count]

def call_of(arguments: darray[usize], walk: mutable Walk&, structs: mutable Structs&) -> Call:
    can Memory.Allocate, Abort.Panic:
        call: mutable Call = Call{arguments: arguments}
        for argument in arguments |call, walk, structs|:
            held: darray[usize] = values_of(argument, walk, structs)
            call.held.extend(held)
            call.pairs.push((argument, held.count))
        call

def start(structs: mutable Structs&) -> void:
    can Memory.Allocate, Abort.Panic:
        walk: mutable Walk = Walk{open: [1.usize()]}
        call: Call = call_of([1.usize()], &walk, structs)
        structs.rows.push(call.held.count)

def main() -> i64:
    0
`
	for store, refused := range map[string]bool{"structs.rows.extend(walk.open)": false, "structs.kept.push(walk.open)": true} {
		errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "record.elisa", strings.Replace(program, "STORE", store, 1)).Errors(), "\n")
		if found := strings.Contains(errors, "call may store"); found != refused || !refused && errors != "" {
			t.Errorf("%s refused: %v, want %v\n%s", store, found, refused, errors)
		}
	}
}

// A record or an enum value is built from a part of each parameter. A function that only reads it
// stores nothing by that, and one that keeps a part of it does.
func TestFreshAggregateOfBothSides(t *testing.T) {
	const program = `struct Scope:
    rows: mutable darray[usize] = []
    lists: mutable darray[darray[usize]] = []

struct Runtime:
    rows: darray[usize]

enum Statement:
    Assign(target: darray[usize], value: darray[usize])
    Pass

struct Pair:
    target: darray[usize]
    value: darray[usize]

def given_away(scope: mutable Scope&) -> darray[usize]:
    can Memory.Allocate, Abort.Panic:
        scope.lists[0]

def emit(statement: Statement, scope: mutable Scope&) -> void:
    can Memory.Allocate, Abort.Panic:
        match statement:
            Statement.Assign(target, value):
                ENUM
                start(scope) if scope.rows.count > 100.usize()
            _:
                pass

def emit_pair(pair: Pair, scope: mutable Scope&) -> void:
    can Memory.Allocate, Abort.Panic:
        RECORD
        start(scope) if scope.rows.count > 100.usize()

def emit_flow(runtime: Runtime&, scope: mutable Scope&) -> void:
    can Memory.Allocate, Abort.Panic:
        emit((Statement.Assign(given_away(scope), runtime.rows)), scope)
        emit_pair(Pair{target: given_away(scope), value: runtime.rows}, scope)

def start(scope: mutable Scope&) -> void:
    can Memory.Allocate, Abort.Panic:
        runtime: Runtime = Runtime{rows: [1.usize()]}
        emit_flow(&runtime, scope)

def main() -> i64:
    0
`
	for name, test := range map[string]struct {
		enum, record string
		refused      bool
	}{
		"both are read":         {"scope.rows.push(value.count + target.count)", "scope.rows.push(pair.value.count + pair.target.count)", false},
		"the enum value stores": {"scope.lists.push(value)", "pass", true},
		"the record stores":     {"pass", "scope.lists.push(pair.value)", true},
	} {
		t.Run(name, func(t *testing.T) {
			source := strings.NewReplacer("ENUM", test.enum, "RECORD", test.record).Replace(program)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "fresh.elisa", source).Errors(), "\n")
			if found := strings.Contains(errors, "call may store"); found != test.refused || !test.refused && errors != "" {
				t.Errorf("refused: %v, want %v\n%s", found, test.refused, errors)
			}
		})
	}
}

// An enum value is built from what a call finds with the help of a parameter. It carries only what
// the call returns of that parameter. The body is scanned directly, as it is where a summary of
// the flow stays open.
func TestFreshEnumValueCarriesWhatItsPayloadsCarry(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "payloads.elisa", `struct Scope:
    lists: mutable darray[darray[usize]] = []

enum Statement:
    Assign(line: usize, value: darray[usize])
    Pass

def found_by(scope: mutable Scope&, given: darray[darray[usize]]) -> darray[usize]:
    can Memory.Allocate, Abort.Panic:
        scope.lists[0] if given.count > 3.usize() else scope.lists[1]

def taken_from(scope: mutable Scope&, given: darray[darray[usize]]) -> darray[usize]:
    can Memory.Allocate, Abort.Panic:
        given[0]

def emit(statement: Statement, scope: mutable Scope&) -> void:
    can Memory.Allocate, Abort.Panic:
        match statement:
            Statement.Assign(line, value):
                scope.lists.push(value)
            _:
                pass

def finds(scope: mutable Scope&, given: darray[darray[usize]]) -> void:
    can Memory.Allocate, Abort.Panic:
        emit(Statement.Assign(given.count, found_by(scope, given)), scope)

def takes(scope: mutable Scope&, given: darray[darray[usize]]) -> void:
    can Memory.Allocate, Abort.Panic:
        emit(Statement.Assign(given.count, taken_from(scope, given)), scope)
`, AnalyzeOptions{})
	a := result.analyzer
	a.currentScope = a.globalScope
	for name, stores := range map[string]bool{"finds": false, "takes": true} {
		mode := a.calleeStoreModeIntoBody(storeScanFindFunc(t, result, name), 1, 0, map[storeScanKey]bool{})
		if (mode != storeNone) != stores {
			t.Errorf("%s stores given: %v, want %v", name, mode != storeNone, stores)
		}
	}
}

// The copied list comes out of a call that is given both parameters.
func TestCloneOfWhatACallGives(t *testing.T) {
	const program = `struct Table:
    lists: mutable darray[darray[usize]] = []

struct Reach:
    lists: darray[darray[usize]]

def reach(carried: darray[darray[usize]], table: mutable Table&) -> Reach:
    can Memory.Allocate, Abort.Panic:
        STORE
        Reach{lists: carried}

def follow(table: mutable Table&, carried: darray[darray[usize]]) -> void:
    can Memory.Allocate, Abort.Panic:
        kept: darray[darray[usize]] = reach(carried, table).lists.clone()
        table.lists.push([1.usize()]) if kept.count > 3.usize()
`
	for store, stores := range map[string]bool{"pass": false, "table.lists.push(carried[0])": true} {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "clone.elisa", strings.Replace(program, "STORE", store, 1), AnalyzeOptions{})
		a := result.analyzer
		a.currentScope = a.globalScope
		mode := a.calleeStoreModeIntoBody(storeScanFindFunc(t, result, "follow"), 1, 0, map[storeScanKey]bool{})
		if (mode != storeNone) != stores {
			t.Errorf("%s: stores carried: %v, want %v", store, mode != storeNone, stores)
		}
	}
}
