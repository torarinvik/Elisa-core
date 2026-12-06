package main

import "testing"

// These programs pin the import-precedence rule for names: declarations on
// the lexical chain (the top level included) come before imports, and a
// selective import comes before a wildcard one.

func TestTopLevelTypeBeatsWildcardImport(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
const enum Mode of i64:
    High = 55
    OnlyT = 155
using WildcardSource
def pick() -> i64:
    value: Mode = .OnlyT
    value.i64()
def main() -> i32:
    pick().i32()
`, "155")
}

func TestTopLevelTypeBeatsSelectiveImport(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module SelectiveSource:
    public:
        const enum Mode of i64:
            High = 33
            OnlyS = 133
const enum Mode of i64:
    High = 55
    OnlyT = 155
using SelectiveSource::Mode
def pick() -> i64:
    value: Mode = .OnlyT
    value.i64()
def main() -> i32:
    pick().i32()
`, "155")
}

func TestEnclosingTopLevelTypeBeatsImports(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
const enum Mode of i64:
    High = 55
    OnlyT = 155
module Outer:
    module Inner:
        using WildcardSource
        def pick() -> i64:
            value: Mode = .OnlyT
            value.i64()
def main() -> i32:
    Outer::Inner::pick().i32()
`, "155")
}

func TestSelectiveImportTypeBeatsWildcard(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module SelectiveSource:
    public:
        const enum Mode of i64:
            High = 33
            OnlyS = 133
module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
using SelectiveSource::Mode
using WildcardSource
def pick() -> i64:
    value: Mode = .OnlyS
    value.i64()
def main() -> i32:
    pick().i32()
`, "133")
}

func TestSelectiveImportTypeBeatsEarlierWildcard(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module SelectiveSource:
    public:
        const enum Mode of i64:
            High = 33
            OnlyS = 133
module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
using WildcardSource
using SelectiveSource::Mode
def pick() -> i64:
    value: Mode = .OnlyS
    value.i64()
def main() -> i32:
    pick().i32()
`, "133")
}

func TestSelectiveImportValueBeatsWildcard(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module SelectiveSource:
    public:
        const enum Mode of i64:
            High = 33
            OnlyS = 133
module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
using SelectiveSource::Mode
using WildcardSource
def pick() -> i64:
    Mode.High.i64()
def main() -> i32:
    pick().i32()
`, "33")
}

func TestSelectiveImportValueBeatsEarlierWildcard(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module SelectiveSource:
    public:
        const enum Mode of i64:
            High = 33
            OnlyS = 133
module WildcardSource:
    public:
        const enum Mode of i64:
            High = 44
            OnlyW = 144
using WildcardSource
using SelectiveSource::Mode
def pick() -> i64:
    Mode.High.i64()
def main() -> i32:
    pick().i32()
`, "33")
}
