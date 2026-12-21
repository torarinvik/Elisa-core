package semantic

import (
	"strings"
	"testing"
)

// A call whose argument the caller's facts entail satisfies the callee's `requires` is recorded as
// proven (linear) — the interprocedural precondition discharge (docs/86 brick 86-5).
func TestRequiresDischargeProvenAtCall(t *testing.T) {
	src := `
def use_off(buf: u8&, off: i32) -> u8:
    requires off >= 0
    return buf[off.usize()]

def caller(buf: u8&) -> u8:
    k: i32 = 5
    return use_off(buf, k)
`
	result := analyzeTreeTestSource(t, "requires_proven.elisa", src)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis, got: %v", errs)
	}
	var proven int
	for _, f := range result.ProofReport {
		if f.Outcome == ProofProvenLinear && strings.Contains(f.Subject, "precondition of use_off") {
			proven++
		}
	}
	if proven != 1 {
		t.Fatalf("expected the precondition of use_off to be proven at the call site, got %d: %+v", proven, result.ProofReport)
	}
}

// A call whose argument the caller's facts prove ALWAYS violates the precondition is a hard error.
func TestRequiresDischargeRefutedAtCall(t *testing.T) {
	src := `
def use_off(buf: u8&, off: i32) -> u8:
    requires off >= 0
    return buf[off.usize()]

def caller(buf: u8&) -> u8:
    k: i32 = -3
    return use_off(buf, k)
`
	result := analyzeTreeTestSourceWithSemanticErrors(t, "requires_refuted.elisa", src)
	errText := strings.Join(result.Errors(), "\n")
	if !strings.Contains(errText, "precondition of \"use_off\" is violated") {
		t.Fatalf("expected a refuted precondition error, got:\n%s", errText)
	}
}

// A cross-variable precondition (`lo <= hi`) discharges when both arguments bound to constants.
func TestRequiresDischargeCrossVariable(t *testing.T) {
	src := `
def span(lo: i32, hi: i32) -> i32:
    requires lo <= hi
    return hi - lo

def caller() -> i32:
    a: i32 = 2
    b: i32 = 9
    return span(a, b)
`
	result := analyzeTreeTestSource(t, "requires_cross_var.elisa", src)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis, got: %v", errs)
	}
	var proven int
	for _, f := range result.ProofReport {
		if f.Outcome == ProofProvenLinear && strings.Contains(f.Subject, "precondition of span") {
			proven++
		}
	}
	if proven != 1 {
		t.Fatalf("expected the cross-variable precondition of span to be proven, got %d: %+v", proven, result.ProofReport)
	}
}

// An argument the caller cannot bound declines soundly: a warning (not an error) and a runtime
// outcome in the report, leaving the callee's own runtime check in force.
func TestRequiresDischargeUnknownWarns(t *testing.T) {
	src := `
def use_off(buf: u8&, off: i32) -> u8:
    requires off >= 0
    return buf[off.usize()]

def caller(buf: u8&, n: i32) -> u8:
    return use_off(buf, n)
`
	result := analyzeTreeTestSource(t, "requires_unknown.elisa", src)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("an unprovable precondition should warn, not error, got: %v", errs)
	}
	var runtime int
	for _, f := range result.ProofReport {
		if f.Outcome == ProofRuntime && strings.Contains(f.Subject, "precondition of use_off") {
			runtime++
		}
	}
	if runtime != 1 {
		t.Fatalf("expected the unprovable precondition to be recorded as runtime, got %d: %+v", runtime, result.ProofReport)
	}
}

// docs/85 gap #4: an `extern f(...) requires <bool>` makes the FFI boundary a CHECKED contract —
// the precondition is discharged at every call site (refuted = compile error; unproven = -strict
// error / debug runtime check), so the caller cannot hand native code an out-of-domain argument.
func TestExternRequiresCheckedAtCallSite(t *testing.T) {
	src := `
extern checked_div(a: i64, b: i64) -> i64 requires b != 0

def bad_call() -> i64:
    return checked_div(10, 0)
`
	r := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "ext_bad.elisa", src, AnalyzeOptions{EnforceStrictProofs: true, EnableSMT: true})
	if !contains(allDiagnostics(r), "precondition of \"checked_div\" is violated") {
		t.Fatalf("passing b=0 to an extern `requires b != 0` must be a compile error, got:\n%s", allDiagnostics(r))
	}

	ok := `
extern checked_div(a: i64, b: i64) -> i64 requires b != 0

def good_call(x: i64) -> i64:
    requires x != 0
    return checked_div(10, x)
`
	r2 := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "ext_ok.elisa", ok, AnalyzeOptions{EnforceStrictProofs: true, EnableSMT: true})
	if errs := r2.Errors(); len(errs) != 0 {
		t.Fatalf("a caller whose own `requires x != 0` establishes the extern precondition should discharge, got:\n%s", strings.Join(errs, "\n"))
	}
}

func TestRequiresReversedLengthEquality(t *testing.T) {
	const source = `
struct Batch:
    data: view[f32]

def consume(left: view[f32], right: view[f32]) -> usize:
    requires left.len == right.len
    left.len

def caller(batch: Batch, other: view[f32]) -> usize can[Abort.Panic]:
    assert(other.len == batch.data.len)
    consume(batch.data, other)
`
	result := analyzeTreeTestSource(t, "reversed_lengths.elisa", source)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("expected a clean analysis: %v", errs)
	}
	for _, fact := range result.ProofReport {
		if fact.Outcome == ProofProvenLinear && strings.Contains(fact.Subject, "precondition of consume") {
			return
		}
	}
	t.Fatalf("reversed assertion did not prove the precondition: %+v", result.ProofReport)
}

func TestRequiresReversedEqualityRejectsStalePlaces(t *testing.T) {
	const prefix = `
struct Record:
    value: mutable i64

def consume(left: Record, right: Record) -> i64:
    requires left.value == right.value
    left.value

def caller(a: Record, b: mutable Record, replacement: Record) -> i64 can[Abort.Panic]:
    assert(b.value == a.value)
`
	for name, body := range map[string]string{
		"mutation": `    b.value <- replacement.value
    consume(a, b)
`,
		"shadow": `    if replacement.value > 0:
        b: Record = replacement
        return consume(a, b)
    0
`,
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeTreeTestSource(t, name+".elisa", prefix+body)
			if errs := result.Errors(); len(errs) != 0 {
				t.Fatalf("expected a valid runtime-checked program: %v", errs)
			}
			for _, fact := range result.ProofReport {
				if fact.Outcome == ProofRuntime && strings.Contains(fact.Subject, "precondition of consume") {
					return
				}
			}
			t.Fatalf("expected a runtime check after %s: %+v", name, result.ProofReport)
		})
	}
}

func TestRequiresGuardedLengths(t *testing.T) {
	const prefix = `
def consume(a: view[f32], b: view[f32], c: mutable view[f32]) -> bool:
    requires a.len == 2 * b.len and c.len == a.len
    true

def caller(values: view[f32], targets: view[f32], signals: mutable view[f32]) -> bool:
`
	for _, tc := range []struct {
		name, guard string
		want        bool
	}{
		{"equal", "values.len != 2 * targets.len or signals.len != values.len", true},
		{"wrong_factor", "values.len != 3 * targets.len or signals.len != values.len", false},
		{"wrong_column", "values.len != 2 * targets.len or signals.len != targets.len", false},
		{"disjunction", "values.len != 2 * targets.len and signals.len != values.len", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := analyzeTreeTestSource(t, "guarded.elisa", prefix+"    return false if "+tc.guard+"\n    consume(values, targets, signals)\n")
			if errs := result.Errors(); len(errs) != 0 {
				t.Fatal(errs)
			}
			for _, fact := range result.ProofReport {
				if strings.Contains(fact.Subject, "precondition of consume") {
					if (fact.Outcome == ProofProvenLinear) != tc.want {
						t.Fatalf("unexpected discharge: %+v", fact)
					}
					return
				}
			}
			t.Fatal("missing proof report")
		})
	}
}

func TestRequiresGuardedLengthsRejectShadow(t *testing.T) {
	const src = `
def use_pair(a: view[f32], b: view[f32]) -> bool:
    requires a.len == b.len
    true

def caller(a: view[f32], b: view[f32], replacement: view[f32]) -> bool:
    return false if a.len != b.len
    if replacement.len > 0:
        b: view[f32] = replacement
        return use_pair(a, b)
    false
`
	result := analyzeTreeTestSource(t, "shadow.elisa", src)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatal(errs)
	}
	for _, fact := range result.ProofReport {
		if strings.Contains(fact.Subject, "precondition of use_pair") && fact.Outcome == ProofRuntime {
			return
		}
	}
	t.Fatalf("unrelated binding inherited the length guard: %+v", result.ProofReport)
}

func TestRequiresFloatLiteralInterval(t *testing.T) {
	const source = `
def checked(value: f64) -> f64:
    requires value >= 1.0e-280 and value < 1.0
    value

def example() -> f64:
    checked(ARG)
`
	for _, arg := range []string{"0.5", "1.0e-280", "0.9999999999999999", "0.0", "1.0", "1.00000000000000001"} {
		result := analyzeTreeTestSourceWithSemanticErrors(t, "float_interval.elisa", strings.Replace(source, "ARG", arg, 1))
		if arg == "0.0" || arg == "1.0" || arg == "1.00000000000000001" {
			if !strings.Contains(strings.Join(result.Errors(), "\n"), "precondition of \"checked\" is violated") {
				t.Errorf("%s should be refuted: %v", arg, result.Errors())
			}
			continue
		}
		if len(result.Errors()) > 0 || hasRuntimeCheck(result) {
			t.Errorf("%s should be proven: %s", arg, allDiagnostics(result))
		}
	}
}

// The closest f32 to this spelling is exactly 1.0. Binary64 arithmetic
// would incorrectly discharge the strict upper bound.
func TestRequiresFloatLiteralRespectsContextualPrecision(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "float_precision.elisa", `
def narrow(value: f32) -> f32:
    requires value < 1.0
    value

def example() -> f32:
    narrow(0.9999999999999999)
`)
	if len(result.Errors()) == 0 && !hasRuntimeCheck(result) {
		t.Fatal("narrowed literal incorrectly proved below one")
	}
}

func TestRequiresFloatLiteralEquality(t *testing.T) {
	result := analyzeTreeTestSource(t, "float_equality.elisa", `
def compare(first: f64, second: f64) -> f64:
    requires first == 1.0 and second != first and second > first and 2.0 <= second
    second

def example() -> f64:
    compare(1.00000000000000001, 2.0)
`)
	if hasRuntimeCheck(result) {
		t.Fatalf("binary64 comparison did not discharge: %s", allDiagnostics(result))
	}
}
