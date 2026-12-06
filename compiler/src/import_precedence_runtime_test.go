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

func TestDefaultReadsWildcardImportWhereDeclared(t *testing.T) {
	t.Parallel()
	expectAliasProgramExit(t, `module Storage:
    module Views:
        public:
            const enum Mode of i64:
                High = 3

    using Views as Short
    using Short

    def level(value: i64 = Mode.High.i64()) -> i64:
        value

def main() -> i32:
    Storage::level().i32()
`, "3")
}

func TestDefaultModuleEnumBeatsImports(t *testing.T) {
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
module Outer:
    const enum Mode of i64:
        High = 11
        OnlyL = 111
    using SelectiveSource::Mode
    using WildcardSource
    def pick(value: i64 = Mode.High.i64()) -> i64:
        value
def main() -> i32:
    Outer::pick().i32()
`, "11")
}

func TestDefaultEnclosingEnumBeatsImports(t *testing.T) {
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
module Outer:
    const enum Mode of i64:
        High = 22
        OnlyE = 122
    module Inner:
        using SelectiveSource::Mode
        using WildcardSource
        def pick(value: i64 = Mode.High.i64()) -> i64:
            value
def main() -> i32:
    Outer::Inner::pick().i32()
`, "22")
}

func TestDefaultSelectiveImportBeatsWildcard(t *testing.T) {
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
def pick(value: i64 = Mode.High.i64()) -> i64:
    value
def main() -> i32:
    pick().i32()
`, "33")
}
