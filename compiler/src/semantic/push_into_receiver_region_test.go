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
