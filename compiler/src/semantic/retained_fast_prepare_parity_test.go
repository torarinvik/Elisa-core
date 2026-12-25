package semantic

import (
	"strings"
	"testing"
)

// An edited body that is prepared by itself gets what the declaration phase would give it.
func TestRetainedFastPreparationMatchesTheDeclarationPhase(t *testing.T) {
	for name, sources := range map[string][]string{
		"rebindable reference": {`def main() -> i64:
    first: mutable i64 = 1
    second: i64 = 2
    mutable current: i64& = &first
    first + second
`, `def main() -> i64:
    first: mutable i64 = 1
    second: i64 = 2
    mutable current: i64& = &first
    current <- &second
    first + second
`},
		"region of what is handed back": {`def give(kept: mutable darray[i64]) -> usize:
    kept.count

def main() -> i64:
    0

def extended(items: mutable darray[i64], twice: bool) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        items.push(1)
        if twice:
            return items
        items
`, `def give(kept: mutable darray[i64]) -> usize:
    kept.count

def main() -> i64:
    0

def extended(items: mutable darray[i64], twice: bool) -> darray[i64]:
    can Memory.Allocate, Abort.Panic:
        items.push(1)
        if twice:
            return zeroed
        items
`},
		"region of a returned view": {`def first(items: mutable darray[u8]&) -> view[u8]:
    can Memory.Allocate, Abort.Panic:
        items.push(65)
        return zeroed
`, `def first(items: mutable darray[u8]&) -> view[u8]:
    can Memory.Allocate, Abort.Panic:
        items.push(65)
        return items[0:1]
`},
		"region for the result of a protocol's function": {`struct Owned:
    items: mutable darray[i64]

protocol Named:
    def owned(number: i64) -> Owned

struct Item:
    held: i64

impl Named for Item:
    def owned(number: i64) -> Owned:
        Owned{items: [number for _ in 0..<number]}

def main() -> i64:
    made: Owned = Item.owned(3)
    made.items[0]
`, `struct Owned:
    items: mutable darray[i64]

protocol Named:
    def owned(number: i64) -> Owned

struct Item:
    held: i64

impl Named for Item:
    def owned(number: i64) -> Owned:
        Owned{items: [number for _ in 0..<number]}

def main() -> i64:
    made: Owned = Item.owned(3)
    made.items[1]
`},
	} {
		t.Run(name, func(t *testing.T) {
			if refusals := updateMatchesFreshAnalysis(t, sources[0], sources[1], sources[0]); refusals[0] != 0 {
				t.Fatalf("the first version is refused: %v", refusals)
			}
		})
	}
}

// A function with an abstract effect is copied for each handler, so its body cannot be prepared
// by itself. An edit of it may be declined, but is never answered wrongly.
func TestRetainedEditOfAFunctionWithAnAbstractEffect(t *testing.T) {
	const source = `effect Tick:
    def ping() -> void

handler static Sink() for Tick:
    def ping() -> void:
        return

module Early:
    def emit() -> i64 can[Tick]:
        Tick.ping()
        return 11

module Late:
    def emit() -> i64 can[Tick]:
        Tick.ping()
        return 22

def main() -> i64:
    can Tick with Sink:
        return Late::emit()
`
	const operation = "        Tick.ping()\n"
	for _, module := range []string{"Early", "Late"} {
		t.Run(module, func(t *testing.T) {
			at := strings.Index(source, "module "+module)
			editMatchesOrIsDeclined(t, source[:at]+strings.Replace(source[at:], operation, "", 1), source)
		})
	}
}

func editMatchesOrIsDeclined(t *testing.T, source, edited string) {
	t.Helper()
	_, state := AnalyzeRetained(retainedParse(t, source), retainedParse(t, source), []byte(source), AnalyzeOptions{})
	updated, err := state.Update(retainedParse(t, edited), retainedParse(t, edited), []byte(edited))
	if err != nil {
		return // A full analysis follows.
	}
	fresh := AnalyzeWithOptions(retainedParse(t, edited), AnalyzeOptions{})
	if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
		t.Fatalf("the update says\n%s\na fresh analysis says\n%s", got, want)
	}
}
