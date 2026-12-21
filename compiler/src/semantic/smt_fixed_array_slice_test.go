//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

const fixedArraySliceRequires = `
def exact(v: view[i64], n: usize) -> usize:
    requires v.len == n
    return n
`

func TestSMTFixedArraySliceLengthRequires(t *testing.T) {
	src := fixedArraySliceRequires + `
def in_bounds(lo: usize, hi: usize) -> usize:
    data: mutable i64[8] = zeroed
    return 0 if lo > hi or hi > 8
    span: view[i64] = data[lo:hi]
    return exact(span, hi - lo)

def clamped(lo: usize, hi: usize) -> usize:
    requires lo == 6 and hi == 10
    data: i64[8] = zeroed
    return exact(data[lo:hi], 2.usize())

def reversed(lo: usize, hi: usize) -> usize:
    requires lo == 6 and hi == 2
    data: i64[8] = zeroed
    return exact(data[lo:hi], 0.usize())
`
	result := analyzeContractStrict(t, "fixed_array_slice_requires.elisa", src)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected fixed-array slice lengths to discharge: %v", errors)
	}
}

func TestSMTFixedArraySliceLengthRejectsUnclampedBounds(t *testing.T) {
	src := fixedArraySliceRequires + `
def out_of_range(lo: usize, hi: usize) -> usize:
    requires lo == 6 and hi == 10
    data: i64[8] = zeroed
    return exact(data[lo:hi], hi - lo)
`
	result := analyzeContractStrict(t, "fixed_array_slice_unclamped.elisa", src)
	if preconditionFailures(result.Errors()) != 1 {
		t.Fatalf("expected the unclamped length to fail: %v", result.Errors())
	}
}

const typedViewLengths = `
def accumulate(source: view[f32], destination: mutable view[f32]) -> void:
    requires source.len == destination.len
    for i in 0..<destination.len:
        destination[i] <- source[i]
`

func TestSMTViewParameterLengths(t *testing.T) {
	result := analyzeContractStrict(t, "view_parameters.elisa", typedViewLengths+`
def apply(total: mutable view[f32], added: view[f32]) -> void:
    return if total.len != added.len or added.len == 0
    accumulate(added, total)
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("guarded view lengths: %v", errors)
	}
}

func TestSMTViewParameterLengthsRejectWrongArgument(t *testing.T) {
	result := analyzeContractStrict(t, "view_wrong_argument.elisa", typedViewLengths+`
def apply(destination: mutable view[f32], source: view[f32], other: view[f32]) -> void:
    return if destination.len != source.len
    accumulate(other, destination)
`)
	if preconditionFailures(result.Errors()) != 1 {
		t.Fatalf("the guard checks a different argument: %v", result.Errors())
	}
}

// A length proof must not introduce an integer model of floating elements.
// In particular, the first element can be NaN.
func TestSMTViewParameterLengthDoesNotProveContents(t *testing.T) {
	result := analyzeContractStrict(t, "view_contents.elisa", `
def checked(xs: view[f32]) -> usize:
    requires xs.len > 0
    requires xs[0] == xs[0]
    xs.len

def read(xs: view[f32]) -> usize:
    return 0 if xs.len == 0
    checked(xs)
`)
	if preconditionFailures(result.Errors()) != 1 {
		t.Fatalf("only the length is known: %v", result.Errors())
	}
}

func TestSMTViewSliceLengthClamps(t *testing.T) {
	result := analyzeContractStrict(t, "view_slice_length.elisa", typedViewLengths+fixedArraySliceRequires+`
def apply(total: mutable view[f32], added: view[f32], lo: usize, hi: usize) -> void:
    return if total.len != added.len
    accumulate(added[lo:hi], total[lo:hi])

def reversed(data: view[i64], lo: usize, hi: usize) -> usize:
    requires hi <= lo
    exact(data[lo:hi], 0.usize())

def clipped(data: view[i64], lo: usize, hi: usize) -> usize:
    requires data.len == 5 and lo == 3 and hi == 9
    exact(data[lo:hi], 2.usize())
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected independently clamped view lengths: %v", errors)
	}
}

func TestSMTViewSliceLengthRejectsDifferentExtents(t *testing.T) {
	result := analyzeContractStrict(t, "short_view_slice.elisa", typedViewLengths+`
def apply(total: mutable view[f32], added: view[f32], lo: usize, hi: usize) -> void:
    requires total.len == 1 and added.len == 3 and lo == 0 and hi == 3
    accumulate(added[lo:hi], total[lo:hi])
`)
	if preconditionFailures(result.Errors()) != 1 {
		t.Fatalf("identical bounds can clamp to different lengths: %v", result.Errors())
	}
}

const projectedViewSlices = fixedArraySliceRequires + `
struct Window:
    data: view[i64]
`

func TestSMTOpenAndProjectedViewSliceLengths(t *testing.T) {
	result := analyzeContractStrict(t, "open_projected_lengths.elisa", projectedViewSlices+`
def whole(data: view[i64]) -> usize:
    exact(data[:], data.len)

def fixed() -> usize:
    data: i64[8] = zeroed
    span: view[i64] = data[:]
    exact(span, 8.usize())

def prefix(window: Window, take: usize) -> usize:
    return 0 if take > window.data.len
    exact(window.data[:take], take)

def suffix(window: Window, start: usize) -> usize:
    return 0 if start > window.data.len
    exact(window.data[start:], window.data.len - start)

def nested(window: Window, start: usize, stop: usize) -> usize:
    return 0 if start > stop or stop > window.data.len
    exact(window.data[:stop][start:], stop - start)
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected the exact clamped lengths: %v", errors)
	}
}

func TestSMTOpenAndProjectedViewSlicesRejectUnprovenLengths(t *testing.T) {
	result := analyzeContractStrict(t, "open_projected_invalid.elisa", projectedViewSlices+`
def wrong_window(window: Window, other: Window, take: usize) -> usize:
    return 0 if take > other.data.len
    exact(window.data[:take], take)

def reversed(window: Window, start: usize) -> usize:
    requires start > window.data.len
    exact(window.data[start:], 1.usize())

def changed_bound(data: view[i64]) -> usize:
    end: mutable usize = 0
    span: view[i64] = data[:end]
    end <- 1
    exact(span, end)

def captures_old_view(first: Window, second: Window) -> usize:
    requires first.data.len != second.data.len
    window: mutable Window = first
    span: view[i64] = window.data[:]
    window <- second
    exact(span, second.data.len)
`)
	errors := result.Errors()
	if len(errors) != 5 || preconditionFailures(errors) != 4 ||
		!strings.Contains(strings.Join(errors, "\n"), "storage dependency facts were invalidated by reassignment of window") {
		t.Fatalf("expected four unproven lengths and a stale-view diagnostic: %v", errors)
	}
}

func TestSMTViewSliceSignedBounds(t *testing.T) {
	result := analyzeContractStrict(t, "signed_bounds.elisa", typedViewLengths+fixedArraySliceRequires+`
def apply(total: mutable view[f32], added: view[f32], lo: i64, hi: i64) -> void:
    return if total.len != added.len
    accumulate(added[lo:hi], total[lo:hi])

def negative_end(data: view[i64], lo: usize, hi: i64) -> usize:
    requires data.len == 5 and lo == 2 and hi == -1
    exact(data[lo:hi], 3.usize())

def negative_start(lo: i64, hi: i64) -> usize:
    requires lo == -1 and hi == 3
    data: i64[8] = zeroed
    exact(data[lo:hi], 0.usize())
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected unsigned clamping after conversion: %v", errors)
	}
}

func TestSMTViewSliceSignedOrderDoesNotImplyEmpty(t *testing.T) {
	result := analyzeContractStrict(t, "signed_order.elisa", fixedArraySliceRequires+`
def reversed(data: view[i64], lo: i64, hi: i64) -> usize:
    requires data.len == 5 and lo == 2 and hi == -1
    exact(data[lo:hi], 0.usize())
`)
	if preconditionFailures(result.Errors()) != 1 {
		t.Fatalf("signed ordering must not prove unsigned emptiness: %v", result.Errors())
	}
}

func TestSMTViewComprehensionLength(t *testing.T) {
	const prefix = fixedArraySliceRequires + `
def check(source: view[i64]) -> usize can[Memory.Allocate, Abort.Panic]:
    data: mutable darray[i64] = `
	for _, tc := range []struct {
		name, init string
		failures   int
	}{
		{"direct", "[0 for _ in source]", 0},
		{"copy", "[v for v in source]", 0},
		{"branch_growth", "[0 for _ in source]\n    if source.len > 0:\n        data.push(1)", 1},
		{"filtered", "[v for v in source if v > 0]", 1},
		{"grown", "[0 for _ in source]\n    data.push(1)", 1},
		{"replaced", "[0 for _ in source]\n    data <- []", 1},
		{"loop_growth", "[0 for _ in source]\n    for _ in source |data|:\n        _ = exact(data[0:data.count], source.len)\n        data.push(1)", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", prefix+tc.init+"\n    exact(data[0:data.count], source.len)\n")
			if errs := result.Errors(); len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatalf("expected %d missing proofs: %v", tc.failures, errs)
			}
		})
	}
}

// A map over a dynamic array, or over a field of a shared record, has the length of its
// source for as long as the source cannot change.
func TestSMTStableSourceComprehensionLength(t *testing.T) {
	const prefix = fixedArraySliceRequires + `
struct FrameOwner:
    frames: darray[i64]

def check(owned: darray[i64], state: FrameOwner&, growing: mutable darray[i64]&, n: usize) -> usize can[Memory.Allocate, Abort.Panic]:
    data: mutable darray[i64] = `
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"array", "[0 for _ in owned]\n    exact(data[0:data.count], owned.count)", 0},
		{"field", "[0 for _ in state.frames]\n    exact(data[0:data.count], state.frames.count)", 0},
		{"reference", "[0 for _ in state.frames]\n    for index in 0..<owned.count |data|:\n        data[0] <- 1\n    exact(data[0:data.count], state.frames.count)", 0},
		{"chosen", "[v if v > 0 else -1 for v in owned]\n    exact(data[0:data.count], owned.count)", 0},
		{"product", "[0 for _ in 0..<2 * n]\n    exact(data[0:data.count], 2 * n)", 0},
		{"mutable_source", "[0 for _ in growing]\n    growing.push(1)\n    exact(data[0:data.count], growing.count)", 1},
		{"filtered", "[v for v in owned if v > 0]\n    exact(data[0:data.count], owned.count)", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", prefix+tc.body+"\n")
			if errs := result.Errors(); len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatalf("expected %d missing proofs: %v", tc.failures, errs)
			}
		})
	}
}

func TestSMTViewComprehensionBooleanFilter(t *testing.T) {
	const prefix = fixedArraySliceRequires + `
def check(source: view[bool], enabled: bool) -> usize can[Memory.Allocate, Abort.Panic]:
    data: mutable darray[i64] = `
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"both", "[0 for _ in source if enabled]\n    if enabled:\n        exact(data[0:data.count], source.len)\n    else:\n        exact(data[0:data.count], 0.usize())", 0},
		{"unchecked", "[0 for _ in source if enabled]\n    exact(data[0:data.count], source.len)", 1},
		{"changed", "[0 for _ in source if enabled]\n    data.push(1)\n    return 0 if not enabled\n    exact(data[0:data.count], source.len)", 1},
		{"element", "[0 for item in source if item]\n    return 0 if not enabled\n    exact(data[0:data.count], source.len)", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", prefix+tc.body+"\n")
			if errs := result.Errors(); len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatalf("expected %d missing proofs: %v", tc.failures, errs)
			}
		})
	}
}

func TestSMTRangeComprehensionLength(t *testing.T) {
	for _, tc := range []struct {
		name, extent, size string
		failures           int
	}{
		{"header", "0..<(source.len + 1)", "source.len + 1", 0},
		{"signed", "0..<n", "n.usize()", 0},
		{"negative", "0..<negative", "0", 0},
		{"offset", "1..<n", "n.usize()", 1},
		{"filtered", "0..<n if i > 0", "n.usize()", 1},
		{"unrelated", "0..<n", "source.len", 1},
		{"negative_not_wrapped", "0..<negative", "negative.usize()", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fixedArraySliceRequires + `
def apply(source: view[i64], n: i64, negative: i64) -> usize can[Memory.Allocate, Abort.Panic]:
    requires n > 0 and negative < 0
    data: mutable darray[i64] = [0 for i in ` + tc.extent + `]
    exact(data[0:data.count], ` + tc.size + `)
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

const fixedFieldSlice = fixedArraySliceRequires + `
struct Window:
    data: mutable i64[8]
`

func TestSMTFixedArrayFieldSliceLength(t *testing.T) {
	result := analyzeContractStrict(t, "fixed_field.elisa", fixedFieldSlice+`
def read(window: mutable Window&, start: usize) -> usize:
    return 0 if start > 5
    span: view[i64] = window.data[start:start + 3]
    return exact(span, 3.usize())
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("fixed field extent should prove the width: %v", errors)
	}
}

func TestSMTFixedArrayFieldSliceRejectsStaleAndClampedBounds(t *testing.T) {
	result := analyzeContractStrict(t, "fixed_field_bounds.elisa", fixedFieldSlice+`
def clamped(window: mutable Window&) -> usize:
    span: view[i64] = window.data[6:9]
    return exact(span, 3.usize())

def stale(window: mutable Window&) -> usize:
    end: mutable usize = 2
    span: view[i64] = window.data[0:end]
    end <- 3
    return exact(span, end)
`)
	if preconditionFailures(result.Errors()) != 2 {
		t.Fatalf("expected both invalid lengths to fail: %v", result.Errors())
	}
}

func TestSMTCountedViewRows(t *testing.T) {
	src := fixedArraySliceRequires + `
def nonempty(n: usize) -> usize:
    requires n > 0
    return n

def by_length(values: view[i64]) -> void:
    for i in 0..<values.len:
        _ = nonempty(values.len)

def rows(source: view[i64], dest: mutable view[i64]) -> void:
    requires source.len > 0
    for i in 0..<dest.len / source.len:
        _ = exact(dest[i * source.len:(i + 1) * source.len], source.len)
`
	if errs := analyzeContractStrict(t, "complete_rows.elisa", src).Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestSMTCountedViewRejectsStaleBounds(t *testing.T) {
	for name, body := range map[string]string{
		"shadow": `    for i in 0..<values.len:
        if i == 0:
            values: view[i64] = []
            _ = exact(values[i:i + 1], 1.usize())`,
		"changed": `    width: mutable usize = 1
    for i in 0..<values.len / width:
        width <- 2
        _ = exact(values[i * width:(i + 1) * width], width)`,
		"short": `    for i in 0..<values.len:
        _ = exact(values[i:i + 2], 2.usize())`,
	} {
		t.Run(name, func(t *testing.T) {
			src := fixedArraySliceRequires + "\ndef check(values: view[i64]) -> void:\n" + body + "\n"
			errs := analyzeContractStrict(t, name+".elisa", src).Errors()
			if !strings.Contains(strings.Join(errs, "\n"), "could not be proven statically") {
				t.Fatalf("expected an unproved slice length, got %v", errs)
			}
		})
	}
}

func TestSMTCountedViewDoesNotReplayReboundHeader(t *testing.T) {
	// The first iteration can shorten the view without changing the captured
	// stop. A later iteration can then yield an empty (clamped) slice.
	src := fixedArraySliceRequires + `
def check(values: mutable view[i64]) -> void:
    for i in 0..<values.len:
        _ = exact(values[i:i + 1], 1.usize())
        values <- values[0:0]
`
	errs := analyzeContractStrict(t, "rebound_header.elisa", src).Errors()
	if !strings.Contains(strings.Join(errs, "\n"), "could not be proven statically") {
		t.Fatalf("a later iteration may see a shorter view, got %v", errs)
	}
}

// A length fits in i64, so an unsigned guard on `.len` also bounds `.len.i64()`.
func TestSMTLengthGuardCoversSignedCast(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
		failures    int
	}{
		{"unsigned_guard", "output.len >= 8", 0},
		{"signed_guard", "output.len.i64() >= 8", 0},
		{"short", "output.len >= 7", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
def write_word(output: mutable view[u8], offset: i64) -> void:
    requires offset >= 0 and offset <= output.len.i64() - 8
    pass

def pack(output: mutable view[u8]) -> void:
    requires ` + tc.guard + `
    write_word(output, 0)
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

// A record argument that holds a float still hands its integer fields to the callee's
// contract; a clause about the float field itself stays unproved.
func TestSMTRecordArgumentWithFloatField(t *testing.T) {
	for _, tc := range []struct {
		name, clause, guard string
		failures            int
	}{
		{"integer_field", "episode.capacity > 0 and count <= 100 / episode.capacity", "capacity <= 0 or count > 100 / capacity", 0},
		{"unguarded", "episode.capacity > 0", "count > 100", 1},
		{"float_field", "episode.confidence >= 0.0", "capacity <= 0", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
struct Episode:
    capacity: i64
    confidence: f64

def mapped(episode: Episode, count: i64) -> i64:
    requires ` + tc.clause + `
    return episode.capacity

def apply(capacity: i64, count: i64, confidence: f64) -> i64:
    return 0 if ` + tc.guard + `
    episode: Episode = Episode{capacity: capacity, confidence: confidence}
    return mapped(episode, count)
`
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}

// A whole slice taken where it is used has the length of its source, also when the source
// is a reassigned linear parameter or a field; a shorter source still fails.
func TestSMTWholeSliceOfReassignedOrFieldArray(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		failures   int
	}{
		{"reassigned_parameter", `
def run(queue: lmut darray[i64]) -> void can[Abort.Panic, Memory.Allocate]:
    requires queue.count > 0
    queue <- queue.resize(queue.count - 1)
    if queue.count > 0:
        sift(queue[0:queue.count], 0, queue.count)
`, 0},
		{"field", `
struct Search:
    queue: mutable darray[i64]

def run(search: lmut Search) -> void can[Abort.Panic, Memory.Allocate]:
    if search.queue.count > 0:
        sift(search.queue[0:search.queue.count], 0, search.queue.count)
`, 0},
		{"shorter_slice", `
def run(queue: lmut darray[i64]) -> void can[Abort.Panic, Memory.Allocate]:
    if queue.count > 1:
        sift(queue[0:queue.count - 1], 0, queue.count)
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `
def sift(queue: mutable view[i64], start: usize, size: usize) -> void can[Abort.Panic]:
    requires start < size and size <= queue.len
    queue[start] <- 0
` + tc.body
			errs := analyzeContractStrict(t, tc.name+".elisa", src).Errors()
			if len(errs) != tc.failures || preconditionFailures(errs) != tc.failures {
				t.Fatal(errs)
			}
		})
	}
}
