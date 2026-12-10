package semantic

import (
	"strings"
	"testing"
)

// `alias Word = i32` is a transparent type alias: Word is i32 in a struct field, a parameter and
// a return type, and arithmetic on it type-checks as i32.
func TestAnalyzeAliasDeclaresTransparentType(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "alias_type.elisa", `
alias Word = i32

struct Cell:
	value: Word

def bump(word: Word) -> Word:
	cell: Cell = Cell{value: word}
	return cell.value + 1

def plain(value: i32) -> i32:
	return bump(value)
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

// An alias declared in a module resolves there and from outside under its qualified name, and
// its target resolves in the declaring module.
func TestAnalyzeModuleScopedAliasType(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "module_alias_type.elisa", `
module Outer:
	module Inner:
		struct Payload:
			marker: i64
		alias HeapPayload = Payload

		def make() -> HeapPayload:
			return Payload{marker: 1}

def read() -> i64:
	payload: Outer::Inner::HeapPayload = Outer::Inner::make()
	return payload.marker
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
}

// A single name that is neither a type nor an effect is one unknown-type error at the alias, and
// uses of the alias add nothing.
func TestAnalyzeAliasOfUnknownNameReportsOnce(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "alias_unknown.elisa", `
alias Nope = Missing

def f(value: Nope) -> i32:
	return 0
`)
	errs := result.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0], `unknown type "Missing"`) {
		t.Fatalf("expected one unknown-type error for the target; got %v", errs)
	}
}

// A single name that is both a type and a permission family is ambiguous.
func TestAnalyzeAliasOfTypeAndPermissionIsAmbiguous(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "alias_ambiguous.elisa", `
struct Memory:
	value: i32

alias Both = Memory
`)
	if got := strings.Join(result.Errors(), "\n"); !strings.Contains(got, `alias "Both" is ambiguous`) {
		t.Fatalf("expected an ambiguity error; got: %s", got)
	}
}

// Effect sets keep working: a comma list and a single permission family both expand in `can`,
// and neither names a type.
func TestAnalyzeAliasEffectSetsStillExpand(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "alias_effects.elisa", `
alias Mem = Memory
alias Both = Memory.Allocate, Abort.Panic

def f() -> i32 can[Mem]:
	return 0

def g() -> i32 can[Both]:
	return f()

def h(value: Mem) -> i32:
	return 0
`)
	got := strings.Join(result.Errors(), "\n")
	if !strings.Contains(got, `unknown type "Mem"`) {
		t.Fatalf("an effect set is not a type; got: %s", got)
	}
	if strings.Contains(got, "permission") {
		t.Fatalf("effect sets must still expand in can; got: %s", got)
	}
}
