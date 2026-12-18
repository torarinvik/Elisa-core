package semantic

import (
	"strings"
	"testing"
)

const helperEffectPrelude = `
effect Ask:
    def read() -> i64

handler static Constant(value: i64) for Ask:
    def read() -> i64:
        resume(value)

def leaf[T](x: T) -> i64 can[Ask]:
    return Ask.read()

def relay[T](x: T) -> i64 can[Ask]:
    return leaf[T](x)
`

func TestEffectHelperChain(t *testing.T) {
	analyzeTreeTestSource(t, "helper_chain.elisa", helperEffectPrelude+`
def main() -> i64:
    can Ask with Constant(31):
        return relay[i64](7)
`)
}

func TestEffectHelperNoLeakedInstallation(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "helper_unhandled.elisa", helperEffectPrelude+`
def main() -> i64:
    can Ask with Constant(1):
        _ = relay[i64](0)
    return relay[i64](0)
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "requires an installed handler for Ask") {
		t.Fatal(all)
	}
}

func TestEffectHelperGrowableCapture(t *testing.T) {
	analyzeTreeTestSource(t, "helper_grow.elisa", `
effect Rows:
    def push_row(value: i64) -> bool

handler static Collect(items: mutable darray[i64]&) for Rows:
    def push_row(value: i64) -> bool:
        can Memory.Allocate, Abort.Panic:
            items.push(value)
        resume(true)

def produce() -> bool can[Rows]:
    return Rows.push_row(5)

def main() -> i64 can[Memory.Allocate, Abort.Panic]:
    items: mutable darray[i64] = []
    can Rows with Collect(&items):
        _ = produce()
    return items[0]
`)
}

func TestEffectHelperMutualRecursion(t *testing.T) {
	analyzeTreeTestSource(t, "helper_cycle.elisa", `
effect Ask:
    def read() -> i64
handler static Constant(value: i64) for Ask:
    def read() -> i64:
        resume(value)
module Readers:
    def first(n: i64) -> i64 can[Ask]:
        return Ask.read() if n == 0
        return second(n - 1)
    def second(n: i64) -> i64 can[Ask]:
        return first(n - 1)
def main() -> i64:
    can Ask with Constant(31):
        return Readers::first(4)
`)
}

func TestEffectHelperForwardsMissingOperation(t *testing.T) {
	analyzeTreeTestSource(t, "helper_forward.elisa", `
effect Ask:
    def read() -> i64
    def other() -> i64
handler static Outer(value: i64) for Ask:
    def read() -> i64:
        resume(value)
    def other() -> i64:
        resume(value + 2)
handler static Inner(value: i64) for Ask:
    def read() -> i64:
        resume(value)
def sum_values() -> i64 can[Ask]:
    return Ask.read() + Ask.other()
def both(first: i64, second: i64) -> i64:
    can Ask with Outer(first):
        can Ask with Inner(second):
            return sum_values()
def main() -> i64:
    return both(3, 8) + both(10, 4)
`)
}

const unusedEffectHelper = `
effect Ask:
    def read(key: i64) -> i64
def unused() -> i64 can[Ask]:
    return Ask.read(1)
def main() -> i64:
    return 0
`

func TestEffectUnusedHelperChecksSignature(t *testing.T) {
	result := analyzeTreeTestSource(t, "unused.elisa", unusedEffectHelper)
	if result.LoweredFile == nil || len(result.LoweredFile.Decls) != 2 {
		t.Fatal("unused operation or helper leaked into emitted program")
	}
	bad := strings.Replace(unusedEffectHelper, "Ask.read(1)", "Ask.read()", 1)
	result = analyzeTreeTestSourceWithSemanticErrors(t, "invalid_unused.elisa", bad)
	if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, "requires an installed handler") || !strings.Contains(all, "argument") {
		t.Fatal(all)
	}
}

func TestEffectUnusedModuleHelperChecksSignature(t *testing.T) {
	const source = `
module Network:
    public:
        effect Ask:
            def read(key: i64) -> i64
        def unused() -> i64 can[Ask]:
            return Ask.read(1)
def main() -> i64:
    return 0
`
	analyzeTreeTestSource(t, "unused_module.elisa", source)
	bad := strings.Replace(source, "Ask.read(1)", "Ask.read()", 1)
	result := analyzeTreeTestSourceWithSemanticErrors(t, "invalid_module.elisa", bad)
	if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, "private to module") || !strings.Contains(all, "argument") {
		t.Fatal(all)
	}
}

func TestEffectHelperHandlerRequiresOwnInstallation(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "handler_missing_installation.elisa", helperEffectPrelude+`
effect Query:
    def price() -> i64

handler static Local() for Query:
    def price() -> i64:
        return relay[i64](0)

def main() -> i64:
    can Ask with Constant(7):
        can Query with Local():
            return Query.price()
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "requires an installed handler for Ask") {
		t.Fatal(all)
	}
}

func TestHandlerUsesOuterOperation(t *testing.T) {
	const source = `
effect SourceAccess:
    def at(i: usize) -> i32
handler static Input(data: view[i32]) for SourceAccess:
    def at(i: usize) -> i32:
        data[i]
effect TargetAccess:
    def put(i: usize) -> void can[SourceAccess]
handler static Output(dest: mutable view[i32]) for TargetAccess:
    def put(i: usize) -> void can[SourceAccess]:
        dest[i] <- SourceAccess.at(i)
def copy() -> void can[SourceAccess, TargetAccess]:
    TargetAccess.put(0)
def main() -> i32:
    source: i32[1] = [2]
    target: mutable i32[1] = []
    can SourceAccess with Input(source[:]):
        can TargetAccess with Output(target[:]):
            copy()
    target[0] - 2
`
	analyzeTreeTestSource(t, "outer_operation.elisa", source)
	for _, test := range []struct{ from, to, want string }{
		{"Input(source[:])", "Input(target[:])", "mutable alias"},
		{"can SourceAccess with Input(source[:]):", "_ =", "requires an installed handler for SourceAccess"},
	} {
		invalid := strings.Replace(source, test.from, test.to, 1)
		result := analyzeTreeTestSourceWithSemanticErrors(t, "outer_operation.elisa", invalid)
		if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, test.want) {
			t.Errorf("expected %q in %s", test.want, all)
		}
	}
}
