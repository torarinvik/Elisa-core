package semantic

import (
	"strings"
	"testing"
)

const scratchParseSource = `
struct Event:
    position: i64
    value: darray[u8]

struct Parsed[@r]:
    digits: darray[u8] @r

def parse[@r](text: view[u8]) -> Parsed[r] can[Abort.Panic, Memory.Allocate]:
    digits: mutable darray[u8] @r = []
    for byte in text |digits|:
        digits.push(byte)
    Parsed{digits: digits}

def event_of[@r](position: i64, text: view[u8]) -> Event can[Abort.Panic, Memory.Allocate]:
    parsed: Parsed[r] = parse[r](text)
    Event{position: position, value: RESULT}

def events_of(rows: darray[darray[u8]]&) -> darray[Event] can[Abort.Panic, Memory.Allocate]:
    for position, row in rows.enumerate() |events: mutable darray[Event] = []| -> events:
        event: mutable Event = Event{position: 0, value: []}
        region scratch(4096):
            event <- event_of[scratch](position.i64(), row[:])
        events <- events.push(event)
`

// A call assigned, inside a region block, to a struct local declared before the block builds
// its result in the local's region; only what it parses lives in the block's region.
func TestCallAssignedToOuterLocalBuildsInItsRegion(t *testing.T) {
	source := strings.Replace(scratchParseSource, "RESULT", "[byte + 1 for byte in parsed.digits]", 1)
	all := analyzeShortCircuitIndexSource(t, "outer_local_destination.elisa", source)
	if strings.Contains(all, "longer-lived region") || strings.Contains(all, "region parameter") {
		t.Fatalf("the event should be built in the outer local's region, got:\n%s", all)
	}
}

// The callee may not hand back a buffer of its region parameter inside a result whose type
// promises caller-owned buffers.
func TestRegionParamBufferInsideRegionlessResultIsRefused(t *testing.T) {
	source := strings.Replace(scratchParseSource, "RESULT", "parsed.digits", 1)
	all := analyzeShortCircuitIndexSource(t, "region_buffer_in_result.elisa", source)
	if !strings.Contains(all, `value tied to region parameter "r" cannot be returned with a region-less type`) {
		t.Fatalf("a region parameter's buffer inside a region-less result must be refused, got:\n%s", all)
	}
}
