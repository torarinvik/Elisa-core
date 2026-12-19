//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

const tryViewValidation = `
error Mismatch:
    Bad

def validate(a: view[i64], b: view[i64], c: view[i64]) -> void error[Mismatch]:
    ensure a.len == b.len and a.len == c.len
    raise Mismatch.Bad if a.len != b.len or a.len != c.len

def exact(a: view[i64], b: view[i64]) -> usize:
    requires a.len == b.len
    a.len

def check(x: view[i64], y: view[i64], z: view[i64], flag: bool) -> usize error[Mismatch]:
`

func TestSMTTryViewPostconditions(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"success", "    try validate(z, y, x)\n    exact(x, y)", true},
		{"unrelated", "    try validate(z, y, y)\n    exact(x, y)", false},
		{"recovered", "    try validate(z, y, x) else void\n    exact(x, y)", false},
		{"branch", "    if flag:\n        try validate(z, y, x)\n    exact(x, y)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", tryViewValidation+tc.body+"\n")
			errors := result.Errors()
			if tc.valid {
				if len(errors) != 0 {
					t.Fatal(errors)
				}
			} else if len(errors) != 1 || !strings.Contains(errors[0], `precondition of "exact"`) {
				t.Fatalf("expected missing proof: %v", errors)
			}
		})
	}
}

func TestSMTTryScalarPostconditions(t *testing.T) {
	const prefix = `
error Budget:
    Invalid

def validate(limit: i64) -> void error[Budget]:
    ensure limit >= 0
    raise Budget.Invalid if limit < 0

def spend(limit: i64) -> i64:
    requires limit >= 0
    limit

def apply(amount: i64) -> i64 error[Budget]:
    try validate(amount)`
	for _, recovery := range []string{"", " else void"} {
		result := analyzeContractStrict(t, "budget.elisa", prefix+recovery+"\n    spend(amount)\n")
		if errs := result.Errors(); (recovery == "" && len(errs) != 0) || (recovery != "" && preconditionFailures(errs) != 1) {
			t.Fatalf("recovery %q: %v", recovery, errs)
		}
	}
}

func TestSMTViewLengthSurvivesElementWrites(t *testing.T) {
	result := analyzeContractStrict(t, "element_write.elisa", fixedArraySliceRequires+`
def apply(values: mutable view[i64], source: view[i64]) -> usize can[Abort.Panic]:
    requires source.len == values.len
    for i in 0..<source.len |values|:
        values[i] <- source[i]
    exact(values, source.len)
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestSMTViewElementWritesDiscardContents(t *testing.T) {
	result := analyzeContractStrict(t, "changed_element.elisa", `
def read(values: darray[i64]) -> usize can[Abort.Panic]:
    requires values.count > 0 and values[0] == 1
    values.count

def apply(values: mutable darray[i64]) -> usize can[Abort.Panic]:
    requires values.count > 0 and values[0] == 1
    values[0] <- 0
    read(values)
`)
	if errs := result.Errors(); len(errs) != 1 || preconditionFailures(errs) != 1 {
		t.Fatalf("expected stale element fact to be dropped: %v", errs)
	}
}

func TestSMTViewLengthInvalidatedByResizeInLoop(t *testing.T) {
	result := analyzeContractStrict(t, "resize_loop.elisa", fixedArraySliceRequires+`
def apply(source: view[i64]) -> usize can[Abort.Panic, Memory.Allocate]:
    values: mutable darray[i64] = [0 for _ in source]
    for i in 0..<source.len |values|:
        values[i] <- source[i]
        values.push(1)
    exact(values[0:values.count], source.len)
`)
	if errs := result.Errors(); len(errs) != 1 || preconditionFailures(errs) != 1 {
		t.Fatalf("expected invalidated count: %v", errs)
	}
}

func TestSMTResizeEstablishesOwnerCount(t *testing.T) {
	for _, tc := range []struct {
		name, statements string
		valid            bool
	}{
		{"manifest", "    values <- values.resize(source.len)\n", true},
		{"statement", "    values.resize(source.len)\n", true},
		{"discard", "    _ = values.resize(source.len)\n", true},
		{"unrelated", "    values <- values.resize(other.len)\n", false},
		{"cleared", "    values <- values.resize(source.len)\n    values <- values.clear()\n", false},
		{"mutated_through_borrow", "    values <- values.resize(source.len)\n    clear(&values)\n", false},
		{"branch", "    if condition:\n        values <- values.resize(source.len)\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeContractStrict(t, tc.name+".elisa", fixedArraySliceRequires+`
def clear(values: mutable darray[i64]&) -> void:
    values.clear()

def apply(source: view[i64], other: view[i64], condition: bool) -> usize can[Abort.Panic, Memory.Allocate]:
    values: mutable darray[i64] = []
`+tc.statements+"    exact(values[0:values.count], source.len)\n")
			errors := result.Errors()
			if tc.valid {
				if len(errors) != 0 {
					t.Fatal(errors)
				}
			} else if len(errors) != 1 || preconditionFailures(errors) != 1 {
				t.Fatalf("expected missing size proof: %v", errors)
			}
		})
	}
}

func TestSMTViewLengthsWithOpaqueGuard(t *testing.T) {
	for _, op := range []string{"or", "and"} {
		src := fixedArraySliceRequires + `
def apply(xs: view[i64], ys: view[i64]) -> usize can[Abort.Panic]:
    return 0 if xs.len != ys.len ` + op + ` (any value in xs where value < 0)
    exact(xs, ys.len)
`
		result := analyzeContractStrict(t, "opaque_guard.elisa", src)
		if errs := result.Errors(); (op == "or" && len(errs) != 0) || (op == "and" && preconditionFailures(errs) != 1) {
			t.Fatalf("operator %s: %v", op, errs)
		}
	}
}

func TestSMTGroupedHeaderFactSurvivesElementWrites(t *testing.T) {
	result := analyzeContractStrict(t, "grouped_header_loop.elisa", `
struct Choice:
    shares: mutable view[f32]
    kept: usize

def fits(scores: usize, experts: usize) -> bool:
    return false if experts == 0
    scores % experts == 0

def aligned(worth: view[f32], shares: view[f32]) -> bool:
    requires worth.len == shares.len
    true

def route(worth: view[f32], choice: Choice, scores: mutable view[f32], experts: usize, finished: bool) -> bool:
    return false if:
        worth.len != choice.shares.len
        not fits(scores.len, experts)
        finished
    for row in 0..<scores.len / experts:
        start = row * choice.kept
        stop = start + choice.kept
        good = aligned(worth[start:stop], choice.shares[start:stop])
        scores[row] <- 1.0 if good else 0.0
    true
`)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatalf("expected the header fact to survive the loop: %v", errors)
	}
}

func TestSMTGroupedGuardDoesNotAssumeChangedFacts(t *testing.T) {
	result := analyzeContractStrict(t, "grouped_header_invalid.elisa", fixedArraySliceRequires+`
def clear_and_decline(values: mutable darray[i64]&) -> bool:
    values.clear()
    false

def replace_and_decline(values: mutable view[i64]) -> bool:
    values[0] <- 1
    false

def read_zero(values: view[i64]) -> i64 can[Abort.Panic]:
    requires values.len > 0 and values[0] == 0
    values[0]

def changed_header(count: usize) -> usize can[Memory.Allocate, Abort.Panic]:
    values: mutable darray[i64] = []
    values <- values.resize(count)
    return 0 if values.count != count or clear_and_decline(&values)
    exact(values[0:values.count], count)

def changed_header_in_then(count: usize) -> usize can[Memory.Allocate, Abort.Panic]:
    values: mutable darray[i64] = []
    values <- values.resize(count)
    if values.count == count and not clear_and_decline(&values):
        return exact(values[0:values.count], count)
    0

def changed_element(values: mutable view[i64]) -> i64 can[Abort.Panic]:
    return 0 if values.len == 0
    return 0 if values[0] != 0 or replace_and_decline(values)
    read_zero(values)

def accepted_for_another_reason(values: view[i64], count: usize, bypass: bool) -> usize:
    if values.len == count or bypass:
        return exact(values, count)
    0

def small(value: i64) -> i64:
    requires value < 10
    value

def raise_and_decline(value: mutable i64&) -> bool:
    value <- 42
    false

def changed_scalar(start: i64) -> i64:
    value: mutable i64 = start
    return 0 if value >= 10 or raise_and_decline(&value)
    small(value)
`)
	if errors := result.Errors(); len(errors) != 5 || preconditionFailures(errors) != 5 {
		t.Fatalf("expected stale guards and a true OR to be rejected: %v", errors)
	}
}

func TestSMTTryBoundResultPostconditions(t *testing.T) {
	const prefix = `
error Invalid:
    Size

def checked(size: i64) -> i64 error[Invalid]:
    ensure size > 0
    raise Invalid.Size if size <= 0
    -1

def use(size: i64) -> i64:
    requires size > 0
    size

def run(count: i64, other: i64) -> i64 error[Invalid]:
`
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"propagated", "    value: i64 = try checked(count)\n    use(count) + value", true},
		{"recovered", "    value: i64 = try checked(count) else 0\n    use(count) + value", false},
		{"other", "    value: i64 = try checked(other)\n    use(count) + value", false},
		{"payload", "    value: i64 = try checked(count)\n    use(value)", false},
		{"shadow", "    if other > 0:\n        count: i64 = try checked(count)\n        return use(count)\n    0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			errs := analyzeContractStrict(t, tc.name+".elisa", prefix+tc.body+"\n").Errors()
			if tc.valid && len(errs) != 0 || !tc.valid && (len(errs) != 1 || !strings.Contains(errs[0], `precondition of "use"`)) {
				t.Fatal(errs)
			}
		})
	}
}
