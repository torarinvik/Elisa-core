package backend

import (
	"strings"
	"testing"
)

func TestLLVMElidesOnlyUnusedAutoArenaCleanup(t *testing.T) {
	const source = `
def buffer(x: i64) -> i64:
    can Memory.Allocate, Abort.Panic:
        values: darray[i64] = [x, x + 1]
        return values[1]

export fn buffer_value(x: i64) -> i64 = buffer
`
	result := parseAndAnalyzeBackendTest(t, "unused_auto_arena.elisa", source)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel3)
	if err != nil {
		t.Fatal(err)
	}
	// The backing buffer uses a separate inferred arena. Its cleanup must
	// survive even though the enclosing function arena never gets used.
	if count := strings.Count(output, "call void @arena_free("); count != 1 {
		t.Fatalf("got %d arena frees, want only the buffer arena's cleanup:\n%s", count, output)
	}
}

func TestLLVMRecordBorrowHasNoArenaCleanup(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "record_borrow.elisa", `struct Rows:
    items: darray[i64]

def forward(rows: Rows) -> i64:
    count(rows)

def count(rows: Rows&) -> i64:
    fields(rows).len.i64()

def fields[@r](rows: Rows& @r) -> view[i64] @r:
    rows.items[:]

def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    rows: Rows = Rows{items: [1, 2]}
    0 if forward(rows) == 2 else 1
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel2)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(output, "call void @arena_free("); count != 1 {
		t.Fatalf("expected only the input buffer cleanup, got %d: %s", count, output)
	}
}

func TestLLVMForwardedGrowthKeepsArenaCleanup(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "forwarded_growth.elisa", `struct Bag:
    items: mutable darray[i64]

def grow(bag: mutable Bag&) -> void can[Memory.Allocate, Abort.Panic]:
    bag.items.push(7) can[Memory.Allocate, Abort.Panic]

def relay(bag: mutable Bag&) -> void can[Memory.Allocate, Abort.Panic]:
    grow(bag) can[Memory.Allocate, Abort.Panic]

def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    bag: mutable Bag = Bag{items: []}
    relay(&bag) can[Memory.Allocate, Abort.Panic]
    0 if bag.items.count == 1 else 1`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "call ptr @arena_alloc(") || strings.Count(output, "call void @arena_free(") != 1 {
		t.Fatalf("expected cleanup for the arena allocated through relay: %s", output)
	}
}

func TestLLVMRecordArgumentsUseDistinctStackSlots(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "record_literals.elisa", `struct Pair:
    left: i64
    right: i64

def total(a: Pair&, b: Pair&) -> i64:
    a.left + a.right + b.left + b.right

def second(x: i64) -> Pair:
    Pair{left: 2, right: x}

def use(x: i64) -> i64:
    total(Pair{left: x, right: 1}, second(x))

export fn total_value(x: i64) -> i64 = use
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatal(err)
	}
	slots := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "record.argument") && strings.Contains(line, "alloca ") {
			slots++
		}
	}
	if slots != 2 {
		t.Fatalf("expected two temporary stack slots, found %d: %s", slots, output)
	}
}
