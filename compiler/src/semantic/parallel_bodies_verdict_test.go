package semantic

import (
	"slices"
	"strings"
	"testing"
)

const verdictTypes = `global region source

struct Row:
    name: sview @source
    line: i64 = 0

enum Decl layout(handle: u32) @source:
    Nothing
    Module(name: sview, members: darray[Decl])
    Scoped(members: darray[Decl])
    Func(name: sview, line: i64)

struct Function:
    name: sview @source
    module: sview @source
    line: i64 = 0

struct Parser:
    functions: mutable darray[Function] @source = []
    rows: mutable darray[Row] @source = []
    KEPT

`

// The function calls itself with a dot and threads the parser. Neither the names nor the
// methods stay in the parser.
const verdictCallee = `def collect(parser: lmut Parser, declarations: darray[Decl]&, module: sview @source, names: dict[u64, u32]&, methods: view[Row]) -> void:
    can Memory.Allocate, Abort.Panic:
        for declaration in declarations |parser|:
            match declaration:
                Decl.Module(name, members):
                    parser <- parser.collect(members, name, names, methods)
                Decl.Scoped(members):
                    parser <- parser.collect(members, module, names, methods)
                Decl.Func(name, line):
                    is_method: bool = any row in methods where row.name == name and row.line == line
                    if not is_method:
                        parser.functions <- parser.functions.push(Function{name: name, module: module, line: line})
                        STORE
                _:
                    pass

`

const verdictCaller = `def gather(parser: lmut Parser, declarations: darray[Decl]&) -> void:
    can Memory.Allocate, Abort.Panic:
        methods: darray[Row] @source = [row for row in parser.rows if row.line == 0]
        names: mutable dict[u64, u32] = {}
        names <- names.put(1, 1)
        parser <- parser.collect(declarations, "", names, methods[:])

`

func verdictProgram(calleeFirst, keeps bool) string {
	kept, store := "", ""
	if keeps {
		kept, store = "kept: mutable darray[dict[u64, u32]] = []", "parser.kept.push(names)"
	}
	functions := verdictCaller + verdictCallee
	if calleeFirst {
		functions = verdictCallee + verdictCaller
	}
	return strings.NewReplacer("KEPT", kept, "STORE", store).Replace(verdictTypes+functions) + `def main() -> i64:
    0
`
}

// What is refused depends neither on the order of the functions nor on how many workers analyze
// them. A body that is not analyzed yet still spells its calls with a dot, and a caller that
// reads it then would take `parser <- parser.collect(names)` for a store of the names.
func TestVerdictIsTheSameForEveryOrderAndNumberOfWorkers(t *testing.T) {
	for _, keeps := range []bool{false, true} {
		for _, calleeFirst := range []bool{true, false} {
			var first []string
			for i, workers := range []string{"0", "1", "2", "8"} {
				t.Setenv("ELISA_PARALLEL_BODIES", workers)
				errors := analyzeTreeTestSourceWithSemanticErrors(t, "verdict.elisa", verdictProgram(calleeFirst, keeps)).Errors()
				if refused := len(errors) != 0; refused != keeps {
					t.Fatalf("callee first %v, keeps the names %v, %s workers: %v", calleeFirst, keeps, workers, errors)
				}
				if i == 0 {
					first = errors
				} else if !slices.Equal(errors, first) {
					t.Fatalf("callee first %v, %s workers: %v\nwith 0: %v", calleeFirst, workers, errors, first)
				}
			}
		}
	}
}

// Functions that call each other have no order in which every callee comes first. Every order
// of the source gives the same answer all the same.
func TestVerdictOfMutuallyRecursiveFunctions(t *testing.T) {
	for i, source := range append(mutualVerdictPrograms(), fieldNamedLikeTheCaller()...) {
		for _, workers := range []string{"1", "8"} {
			t.Setenv("ELISA_PARALLEL_BODIES", workers)
			if errors := analyzeTreeTestSourceWithSemanticErrors(t, "verdict.elisa", source).Errors(); len(errors) != 0 {
				t.Fatalf("order %d, %s workers: %v", i, workers, errors)
			}
		}
	}
}

// mutualVerdictPrograms are two functions that call each other and their caller, in every order.
func mutualVerdictPrograms() (sources []string) {
	walk := `def walk(parser: lmut Parser, declarations: darray[Decl]&, names: dict[u64, u32]&) -> void:
    can Memory.Allocate, Abort.Panic:
        for declaration in declarations |parser|:
            match declaration:
                Decl.Module(name, members):
                    parser <- parser.enter(members, name, names)
                _:
                    parser.rows <- parser.rows.push(Row{name: "", line: 1})

`
	enter := `def enter(parser: lmut Parser, declarations: darray[Decl]&, module: sview @source, names: dict[u64, u32]&) -> void:
    can Memory.Allocate, Abort.Panic:
        parser.rows <- parser.rows.push(Row{name: module, line: 0})
        parser <- parser.walk(declarations, names)

`
	caller := `def gather(parser: lmut Parser, declarations: darray[Decl]&) -> void:
    can Memory.Allocate, Abort.Panic:
        names: mutable dict[u64, u32] = {}
        names <- names.put(1, 1)
        parser <- parser.walk(declarations, names)

`
	types := strings.Replace(verdictTypes, "KEPT", "", 1)
	for _, functions := range []string{walk + enter + caller, enter + walk + caller, caller + walk + enter, caller + enter + walk, walk + caller + enter, enter + caller + walk} {
		sources = append(sources, types+functions+"def main() -> i64:\n    0\n")
	}
	return sources
}

// fieldNamedLikeTheCaller are programs whose callee reads a field with the name of its caller.
// The call graph goes by names, so it holds the two for functions that call each other.
func fieldNamedLikeTheCaller() (sources []string) {
	for _, calleeFirst := range []bool{true, false} {
		source := strings.NewReplacer("def gather(", "def rows(", "line: line})", "line: line + i64(parser.rows.len)})").Replace(verdictProgram(calleeFirst, false))
		sources = append(sources, source)
	}
	return sources
}

// A build that stops after every declaration and is taken up again, and one that goes through
// in one step, judge and report like a whole analysis.
func TestResumedBuildJudgesLikeAWholeAnalysis(t *testing.T) {
	broken := `def first() -> i64:
    missing_one

def second() -> i64:
    first() + missing_two
`
	sources := append(mutualVerdictPrograms(), fieldNamedLikeTheCaller()...)
	for _, keeps := range []bool{false, true} {
		for _, calleeFirst := range []bool{true, false} {
			source := verdictProgram(calleeFirst, keeps)
			sources = append(sources, source, source+broken)
		}
	}
	for i, source := range sources {
		want := retainedDiagnostics(AnalyzeWithOptions(retainedParse(t, source), AnalyzeOptions{}))
		for _, step := range []int{1, 0} {
			build, err := BeginAnalysisBuild(retainedParse(t, source), nil, []byte(source), AnalyzeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var result *Result
			for result == nil {
				if step != 0 {
					data, err := build.MarshalState()
					if err != nil {
						t.Fatal(err)
					}
					if build, err = RestoreAnalysisBuild(data); err != nil {
						t.Fatal(err)
					}
				}
				if result, _, err = build.Advance(step, 0); err != nil {
					t.Fatal(err)
				}
			}
			if got := retainedDiagnostics(result); got != want {
				t.Fatalf("program %d, %d declarations a step: the build says\n%s\na whole analysis says\n%s", i, step, got, want)
			}
		}
	}
}

// An edit of the caller or of the recursive callee is judged like a fresh analysis.
func TestRetainedVerdictOfARecursiveCallee(t *testing.T) {
	sources := append([]string{verdictProgram(true, false), verdictProgram(false, false)}, fieldNamedLikeTheCaller()...)
	for _, workers := range []string{"1", "8"} {
		t.Setenv("ELISA_PARALLEL_BODIES", workers)
		for i, source := range sources {
			caller := strings.Replace(source, "names.put(1, 1)", "names.put(2, 1)", 1)
			callee := strings.Replace(caller, "module: module, line: line", "module: module, line: 1 + line", 1)
			for version, refusals := range updateMatchesFreshAnalysis(t, source, caller, callee, source) {
				if refusals != 0 {
					t.Fatalf("%s workers, program %d: version %d has %d refusals", workers, i, version, refusals)
				}
			}
		}
	}
}

// A parameter that is a function has no declaration, so nothing is concluded about the arguments
// of its calls, neither from the function whose parameter it is nor in another order of the bodies.
func TestSinkArgumentsOfAFunctionParameterStayUnknown(t *testing.T) {
	source := `def apply(f: fn(i64) -> i64, value: i64) -> i64:
    return f(value)

def use(offset: i64) -> i64:
    return apply(fn(n) => n + offset, 3)
`
	for range 20 {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "apply.elisa", source)
		if len(result.Errors()) != 0 {
			t.Fatal(result.Errors())
		}
		symbol, ok := result.GlobalScope.Lookup("apply")
		if !ok {
			t.Fatal("apply is not declared")
		}
		if given := symbol.Type.(*FuncType).Params[0].(*FuncType); given.SinkParamsKnown || given.SinkParams != nil {
			t.Fatalf("noted %v for the parameter f", given.SinkParams)
		}
	}
}
