package main

import (
	"strings"
	"testing"
)

// These programs pin the module-alias rules: an alias belongs to the module it
// is written in, the nearest alias hides outer names, and a name its target
// lacks is refused rather than read from a same-named top-level module.

// expectAliasProgramExit compiles and runs prog and wants main's exit code.
func expectAliasProgramExit(t *testing.T, prog string, code string) {
	t.Helper()
	status, out := s4CompileRun(t, prog)
	if status != "RUNERR" || !strings.HasSuffix(out, "exit status "+code) {
		t.Fatalf("got status=%s output=%q, want exit status %s", status, out, code)
	}
}

// expectAliasProgramRefused wants prog refused with a message containing want.
func expectAliasProgramRefused(t *testing.T, prog string, want string) {
	t.Helper()
	status, out := s4CompileRun(t, prog)
	if status != "REJECTED" || !strings.Contains(out, want) {
		t.Fatalf("got status=%s output=%q, want refusal containing %q", status, out, want)
	}
}

func TestNearerAliasHidesOuterModuleInBody(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Outer:
    module Mode:
        public:
            const enum Kind of i64:
                High = 11
    module Inner:
        module Actual:
            public:
                const enum Kind of i64:
                    High = 73
        using Actual as Mode
        def pick() -> i64:
            Mode::Kind.High.i64()

def main() -> i32:
    Outer::Inner::pick().i32()
`, "73")
}

func TestAliasTargetMissingMemberIsRefused(t *testing.T) {
	t.Parallel()
	expectAliasProgramRefused(t, `module X:
    public:
        const enum Mode of i64:
            High = 58

module Holder:
    module Real:
        public:
            const enum OtherMode of i64:
                Value = 1
    using Real as X
    def pick() -> i64:
        X::Mode.High.i64()

def main() -> i32:
    Holder::pick().i32()
`, `undefined identifier "X.Mode"`)
}

func TestNearerAliasHidesOuterModuleInDefault(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Outer:
    module Mode:
        public:
            const enum Kind of i64:
                High = 11
    module Inner:
        module Actual:
            public:
                const enum Kind of i64:
                    High = 73
        using Actual as Mode
        def pick(value: i64 = Mode::Kind.High.i64()) -> i64:
            value

def main() -> i32:
    Outer::Inner::pick().i32()
`, "73")
}

func TestAliasDefaultResolvesWhereDeclaredNotAtCallSite(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Target:
    public:
        const enum Mode of i64:
            High = 41

module Scope:
    using Target as Shared
    def pick(value: i64 = Shared::Mode.High.i64()) -> i64:
        value

def main() -> i32:
    Scope::pick().i32()
`, "41")
}

func TestAliasDefaultValueUsesSameTargetAsParameterType(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module ScopeAliasTarget:
    public:
        const enum Mode of i64:
            High = 10

module FallbackAlias:
    public:
        const enum Mode of i64:
            High = 20

module Scope:
    using ScopeAliasTarget as FallbackAlias
    def pick(value: FallbackAlias::Mode = FallbackAlias::Mode.High) -> i64:
        value.i64()

def main() -> i32:
    Scope::pick().i32()
`, "10")
}

func TestModuleRelativeDefaultResolvesWhereDeclared(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Scope:
    module Inner:
        public:
            const enum Kind of i64:
                High = 7
    def pick(value: i64 = Inner::Kind.High.i64()) -> i64:
        value

def main() -> i32:
    Scope::pick().i32()
`, "7")
}

// An alias target names the module of that name before an alias of it, so
// the two aliases below have one target each and do not conflict.
func TestAliasTargetNamedLikeAnotherAliasIsNotAConflict(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module ForwardBase:
    public:
        const enum Mode of i64:
            High = 86

module Second:
    public:
        const enum Mode of i64:
            High = 85

using Second as First
using ForwardBase as Second

def main() -> i32:
    First::Mode.High.i64().i32()
`, "85")
}

// Two wildcard imports that both supply a type leave its bare name unknown.
func TestTypeFromTwoWildcardUsingsIsRefused(t *testing.T) {
	t.Parallel()
	expectAliasProgramRefused(t, `module A:
    public:
        const enum Mode of i64:
            High = 4
module B:
    public:
        const enum Mode of i64:
            High = 5
using A
using B

def main() -> i32:
    Mode.High.i64().i32()
`, `undefined identifier "Mode"`)
}

// An alias is a second name for its module, so importing through it imports
// from the module it names.
func TestWildcardImportThroughAlias(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Settings:
    public:
        const enum AliasMode of i64:
            High = 33

module Scope:
    using Settings as Config
    using Config
    def pick() -> i64:
        AliasMode.High.i64()

def main() -> i32:
    Scope::pick().i32()
`, "33")
}

func TestSelectiveImportThroughAlias(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Settings:
    public:
        const enum AliasMode of i64:
            High = 34

module Scope:
    using Settings as Config
    using Config::AliasMode
    def pick() -> i64:
        AliasMode.High.i64()

def main() -> i32:
    Scope::pick().i32()
`, "34")
}

// An alias written before a module path shadows a module of the same name in
// it, as it does in an expression: `P::Inner` below names `Parent::Inner`, not
// the top-level module `P`'s `Inner`.
func TestAliasTargetReadsAnEarlierAliasBeforeAModule(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Parent:
    public:
        module Inner:
            public:
                module Deep:
                    public:
                        def deep_load() -> i64:
                            return 41

module P:
    public:
        module Inner:
            public:
                def shallow_load() -> i64:
                    return 7

using Parent as P
using P::Inner as PI

def main() -> i32:
    PI::Deep::deep_load().i32() + P::Inner::Deep::deep_load().i32() - 40
`, "42")
}
