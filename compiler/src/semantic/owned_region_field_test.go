//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A struct with an `owned region` field owns that region: it takes the region by `move`,
// moves rather than copies, frees the region when it dies, and `destroy holder` frees it
// early and consumes the holder.
func TestOwnedRegionField(t *testing.T) {
	const holder = `struct Holder:
    memory: owned region
    total: i64

`
	for _, tc := range []struct {
		name, body, want string
	}{
		{"implicit_drop", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    holder.total\n", ""},
		{"destroy_holder", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    total: i64 = holder.total\n    destroy holder\n    total\n", ""},
		{"region_copied", "    region memory(4096)\n    holder: Holder = Holder{memory: memory, total: 1}\n    holder.total\n", "region \"memory\" is move-only: write `move memory`"},
		{"use_after_destroy", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    destroy holder\n    holder.total\n", "usage facts were consumed by destroy of \"holder\""},
		{"destroyed_twice", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    destroy holder\n    destroy holder\n    0\n", "usage facts were consumed by destroy of \"holder\""},
		{"holder_copied", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    copy: Holder = holder\n    holder.total + copy.total\n", "must be moved explicitly"},
		{"moved_region_destroyed", "    region memory(4096)\n    holder: Holder = Holder{memory: move memory, total: 1}\n    destroy memory\n    holder.total\n", "region \"memory\" has already been destroyed"},
		{"destroy_plain_value", "    count: i64 = 3\n    destroy count\n    0\n", "`destroy` takes a region or a value that owns one"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := holder + "def main() -> i64:\n" + tc.body
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "owned_region_"+tc.name+".elisa", source, AnalyzeOptions{})
			errors := strings.Join(result.Errors(), "\n")
			if tc.want == "" && errors != "" {
				t.Fatalf("expected no errors, got:\n%s", errors)
			}
			if tc.want != "" && !strings.Contains(errors, tc.want) {
				t.Fatalf("expected %q, got:\n%s", tc.want, errors)
			}
		})
	}
}

// A struct that holds a value with a destructor is dropped too (docs/126 D3), so it is
// affine: it moves rather than copies.
func TestSynthesizedDropMakesHolderAffine(t *testing.T) {
	source := `struct Handle:
    code: i32

def __drop__(self: Handle) -> void:
    pass

struct Pair:
    first: Handle
    count: i64

def main() -> i64:
    pair: Pair = Pair{first: Handle{code: 1}, count: 2}
    copy: Pair = pair
    copy.count
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "synthesized_drop_affine.elisa", source, AnalyzeOptions{})
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, "must be moved explicitly") {
		t.Fatalf("expected a holder of a drop type to be move-only, got:\n%s", errors)
	}
}

// A field declared `@memory` lives in its holder's owned region `memory`. Values built in the
// holder's literal land there, and the holder's lifetime bounds every value read from it.
func TestTiedRegionField(t *testing.T) {
	const holder = `struct Holder:
    memory: owned region
    values: mutable darray[i64] @memory

def open() -> Holder:
    region memory(4096)
    values: darray[i64] @memory = [1, 2, 3]
    Holder{memory: move memory, values: move values}

`
	for _, tc := range []struct {
		name, source, want string
	}{
		{"grows_in_holder_region", "def grow(holder: mutable Holder&) -> void:\n    holder.values.push(4)\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    grow(&holder)\n    holder.values.push(5)\n    holder.values[4]\n", ""},
		{"value_built_in_holder_region", "struct Box:\n    memory: owned region\n    items: darray[i64] @memory\n\ndef pack() -> Box:\n    region memory(4096)\n    items: darray[i64] = [1]\n    Box{memory: move memory, items: move items}\n\ndef main() -> i64:\n    box: Box = pack()\n    box.items[0]\n", ""},
		{"value_built_outside", "struct Box:\n    memory: owned region\n    items: darray[i64] @memory\n\ndef pack() -> Box:\n    items: darray[i64] = [1]\n    region memory(4096)\n    Box{memory: move memory, items: move items}\n\ndef main() -> i64:\n    box: Box = pack()\n    box.items[0]\n", "this value lives in an inferred local region"},
		{"returned_from_local_holder", "def leak() -> darray[i64]:\n    holder: mutable Holder = open()\n    holder.values\n\ndef main() -> i64:\n    leak()[0]\n", "returned value lives in a region owned by local \"holder\""},
		{"scalar_read_through_optional_borrow", "def count(holder: mutable Holder&?) -> i64:\n    if holder is live:\n        live.values.push(4)\n        return live.values.count.i64()\n    0\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    count(&holder)\n", ""},
		{"destroy_through_reference", "def close(holder: mutable Holder&) -> void:\n    destroy holder\n    holder.values.push(1)\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    close(&holder)\n    holder.values[0]\n", ""},
		{"destroy_through_readonly_reference", "def close(holder: Holder&) -> void:\n    destroy holder\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    close(&holder)\n    0\n", "must be a mutable reference"},
		{"read_after_destroy_through_reference", "def close(holder: mutable Holder&) -> i64:\n    kept: darray[i64] = holder.values\n    destroy holder\n    kept[0]\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    close(&holder)\n", "invalidated by destroy of \"holder\""},
		{"scalar_read_returned_from_local_holder", "def main() -> i64:\n    holder: Holder = open()\n    holder.values.count.i64()\n", ""},
		{"read_after_destroy", "def main() -> i64:\n    holder: mutable Holder = open()\n    kept: darray[i64] = holder.values\n    destroy holder\n    kept[0]\n", "invalidated by destroy of \"holder\""},
		{"kept_through_borrow", "struct Keeper:\n    values: darray[i64]\n\ndef keep(holder: Holder&) -> Keeper:\n    Keeper{values: holder.values}\n\ndef main() -> i64:\n    holder: mutable Holder = open()\n    keeper: Keeper = keep(&holder)\n    destroy holder\n    keeper.values[0]\n", "invalidated by destroy of \"holder\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "tied_region_"+tc.name+".elisa", holder+tc.source, AnalyzeOptions{})
			errors := strings.Join(result.Errors(), "\n")
			if tc.want == "" && errors != "" {
				t.Fatalf("expected no errors, got:\n%s", errors)
			}
			if tc.want != "" && !strings.Contains(errors, tc.want) {
				t.Fatalf("expected %q, got:\n%s", tc.want, errors)
			}
		})
	}
}

// A holder drops each of its fields when it dies, so a field whose drop cannot be disarmed
// cannot be moved out of it alone.
func TestMoveOutOfDroppedFieldIsRejected(t *testing.T) {
	source := `struct Handle:
    code: i32

def __drop__(self: Handle) -> void:
    pass

struct Pair:
    left: Handle
    right: Handle

def keep(handle: Handle) -> i32:
    code: i32 = handle.code
    handle.drop()
    code

def main() -> i64:
    pair: Pair = Pair{left: Handle{code: 1}, right: Handle{code: 2}}
    keep(move pair.left).i64()
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "move_out_of_dropped_field.elisa", source, AnalyzeOptions{})
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, `cannot move field "left" out of "pair"`) {
		t.Fatalf("expected the partial move to be rejected, got:\n%s", errors)
	}
}

func TestCaughtOwnerCannotBeDestroyedTwice(t *testing.T) {
	const source = `error Failure:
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
            destroy storage
            destroy storage
            0
        error failure:
            1
`
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "catch_double_destroy.elisa", source, AnalyzeOptions{})
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, `usage facts were consumed by destroy of "storage"`) {
		t.Fatalf("expected a consumed catch payload diagnostic, got:\n%s", errors)
	}
}
