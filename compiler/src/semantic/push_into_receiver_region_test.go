package semantic

import (
	"strings"
	"testing"
)

const pushedRunType = `
struct Run:
    length: i64
    name: darray[u8]
`

// A value built in the argument of a push onto a container in a named region is built in
// that region, so it outlives nothing it is stored beside.
func TestPushedValueIsBuiltInReceiverRegion(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "push_receiver_region.elisa", pushedRunType+`
def append_run[@owner](runs: mutable darray[Run]& @owner, text: view[u8]) -> void can[Abort.Panic, Memory.Allocate]:
    runs.push(Run{length: 1, name: darray[u8](text)})
`)
	if strings.Contains(all, "longer-lived region") {
		t.Fatalf("a value built in the push argument should live in the receiver's region, got:\n%s", all)
	}
}

// A value built earlier in a shorter region keeps that region: pushing it is still refused.
func TestPushedValueFromShorterRegionIsRefused(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "push_shorter_region.elisa", pushedRunType+`
def append_run[@owner](runs: mutable darray[Run]& @owner, text: view[u8]) -> void can[Abort.Panic, Memory.Allocate]:
    region scratch(4096):
        built: Run = Run{length: 1, name: darray[u8](text)}
        runs.push(built)
`)
	if !strings.Contains(all, "longer-lived region") {
		t.Fatalf("a value built in a shorter region must not be pushed into the receiver's region, got:\n%s", all)
	}
}

const pushedNestedRunType = `
struct Nested:
    name: darray[u8]
    parts: darray[darray[u8]]

def parts_of(text: view[u8]) -> darray[darray[u8]] can[Abort.Panic, Memory.Allocate]:
    [darray[u8](text[index:index + 1]) for index in 0..<text.len]
`

// What a call or a nested producer inside the pushed value builds lands in the receiver's
// region as well.
func TestPushedValueBuildsNestedPartsInReceiverRegion(t *testing.T) {
	for _, parts := range []string{"parts_of(text)", "[darray[u8](text[index:index + 1]) for index in 0..<text.len]"} {
		all := analyzeShortCircuitIndexSource(t, "push_nested_parts.elisa", pushedNestedRunType+`
def append_nested[@owner](runs: mutable darray[Nested]& @owner, text: view[u8]) -> void can[Abort.Panic, Memory.Allocate]:
    runs.push(Nested{name: darray[u8](text), parts: `+parts+`})
`)
		if strings.Contains(all, "longer-lived region") {
			t.Fatalf("parts built by %s should live in the receiver's region, got:\n%s", parts, all)
		}
	}
}

// Parts built earlier in a shorter region keep that region inside a pushed value.
func TestPushedValueWithShorterNestedPartsIsRefused(t *testing.T) {
	all := analyzeShortCircuitIndexSource(t, "push_shorter_parts.elisa", pushedNestedRunType+`
def append_nested[@owner](runs: mutable darray[Nested]& @owner, text: view[u8]) -> void can[Abort.Panic, Memory.Allocate]:
    region scratch(4096):
        parts: darray[darray[u8]] = parts_of(text)
        runs.push(Nested{name: darray[u8](text), parts: parts})
`)
	if !strings.Contains(all, "longer-lived region") {
		t.Fatalf("parts built in a shorter region must not be pushed into the receiver's region, got:\n%s", all)
	}
}
