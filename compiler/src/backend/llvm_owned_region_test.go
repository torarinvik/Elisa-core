//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// A struct that owns a region and a value with a destructor drops both when it dies, in
// reverse field order.
func TestSynthesizedDropFreesRegionAndRunsFieldDestructor(t *testing.T) {
	src := `struct Handle:
    code: i32

def __drop__(self: Handle) -> void:
    pass

struct Holder:
    memory: owned region
    handle: Handle

def main() -> i64:
    region memory(4096)
    holder: Holder = Holder{memory: move memory, handle: Handle{code: 1}}
    0
`
	result := parseAndAnalyzeBackendTest(t, "synthesized_drop_holder.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	body := functionBody(t, output, "main")
	destructor := strings.Index(body, "__drop__")
	free := strings.Index(body, "call void @arena_free(ptr %aggregate.drop.field")
	if destructor < 0 || free < destructor {
		t.Fatalf("the holder must run the handle's destructor, then free its region:\n%s", body)
	}
}

// A value built for a tied field allocates in the holder's region, and a holder that keeps all
// its storage in its own region takes no region from its caller.
func TestTiedFieldAllocatesInHolderRegion(t *testing.T) {
	src := `struct Learner:
    seen: mutable darray[i64]
    total: mutable i64

struct Capsule:
    memory: owned region
    learner: mutable Learner @memory

def new_learner() -> Learner:
    Learner{seen: [7, 8, 9], total: 0}

def open() -> Capsule:
    region memory(4096)
    Capsule{memory: move memory, learner: new_learner()}

def step(owner: mutable Capsule&, value: i64) -> void:
    owner.learner.seen.push(value)

def main() -> i64:
    capsule: mutable Capsule = open()
    step(&capsule, 4)
    capsule.learner.seen[3]
`
	result := parseAndAnalyzeBackendTest(t, "tied_field_region.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	for _, want := range []string{"define %Capsule @open() ", "define void @step(ptr %0, i64 %1) "} {
		if !strings.Contains(output, want) {
			t.Fatalf("expected %q: a self-contained holder takes no caller region:\n%s", want, output)
		}
	}
	if body := functionBody(t, output, "open"); !strings.Contains(body, "call %Learner @new_learner(ptr %memory)") {
		t.Fatalf("the tied field's value must be built in the holder's region:\n%s", body)
	}
}

// Assigning over a value with a destructor runs it on the old value, through a reference too.
func TestOverwriteDropsTheOldValue(t *testing.T) {
	src := `struct Handle:
    code: i32

def __drop__(self: Handle) -> void:
    pass

def replace(slot: mutable Handle&) -> void:
    slot <- Handle{code: 2}

def main() -> i64:
    handle: mutable Handle = Handle{code: 1}
    replace(&handle)
    handle <- Handle{code: 3}
    0
`
	result := parseAndAnalyzeBackendTest(t, "overwrite_drops.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	body := functionBody(t, output, "replace")
	destructor := strings.Index(body, "__drop__")
	store := strings.LastIndex(body, "store %Handle")
	if destructor < 0 || store < destructor {
		t.Fatalf("a store through a reference must drop the old value first:\n%s", body)
	}
	if main := functionBody(t, output, "main"); strings.Count(main, "drop.run") < 2 {
		t.Fatalf("reassigning a local must drop the old value while it is live:\n%s", main)
	}
}

// `destroy` through a mutable reference frees the holder's region and resets it and the
// fields that live in it to zero, leaving the holder's other fields as they were.
func TestDestroyThroughReferenceResetsHolder(t *testing.T) {
	src := `struct Learner:
    seen: mutable darray[i64]

struct Capsule:
    memory: owned region
    learner: mutable Learner @memory
    closed: mutable bool

def close(owner: mutable Capsule&) -> void:
    destroy owner
    owner.closed <- true

def main() -> i64:
    region memory(4096)
    capsule: mutable Capsule = Capsule{memory: move memory, learner: Learner{seen: [1]}, closed: false}
    close(&capsule)
    0
`
	result := parseAndAnalyzeBackendTest(t, "destroy_through_reference.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	body := functionBody(t, output, "close")
	learner := strings.Index(body, "store %Learner zeroinitializer")
	free := strings.Index(body, "call void @arena_free(ptr %holder.reset.field")
	region := strings.Index(body, "store %Arena zeroinitializer")
	if learner < 0 || free < learner || region < free || strings.Contains(body, "store i1 false") {
		t.Fatalf("close must empty the learner, free the region, then empty it, and keep closed:\n%s", body)
	}
}

// An `and` that stands as a value, with a pattern on its left, runs its right operand only
// where the pattern matched, reading what it bound.
func TestPatternAndValueReadsItsBinding(t *testing.T) {
	src := `enum Shape:
    Circle(radius: i64)
    Square(side: i64)

def large(shapes: darray[Shape]&) -> darray[bool]:
    [shape is Shape.Circle(radius) and radius > 2 for shape in shapes]

def main() -> i64:
    shapes: darray[Shape] = [Shape.Square(side: 3), Shape.Circle(radius: 4)]
    found: darray[bool] = large(&shapes)
    1 if found[1] else 0
`
	result := parseAndAnalyzeBackendTest(t, "pattern_and_value.elisa", src)
	output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	body := functionBody(t, output, "large")
	if !strings.Contains(body, "logic.matched") || !strings.Contains(body, "logic.result") {
		t.Fatalf("the right operand must run in the matched block and the result go through a slot:\n%s", body)
	}
}

func TestCatchOwnedRegion(t *testing.T) {
	for _, action := range []string{"destroy storage", "pass"} {
		t.Run(action, func(t *testing.T) {
			src := `error Failure:
    Empty

struct Storage:
    memory: owned region

def open(fail: bool) -> Storage error[Failure]:
    raise Failure.Empty if fail
    region memory(4096)
    Storage{memory: move memory}

def main() -> i64:
    catch open(false):
        storage:
            ` + action + `
            0
        error failure:
            1
`
			result := parseAndAnalyzeBackendTest(t, "catch_owned.elisa", src)
			output, err := generateLLVMIRWithDefaultPackedLoweringForTest(result)
			if err != nil {
				t.Fatalf("lower: %v", err)
			}
			body := functionBody(t, output, "main")
			if !strings.Contains(body, "call void @arena_free(") {
				t.Fatalf("missing successful payload cleanup:\n%s", body)
			}
		})
	}
}
