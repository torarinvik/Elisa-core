//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// SOUNDNESS: SMT symbols are keyed by spelling, so a binding that shadows another must not inherit
// the other's facts. Each case returns a value that violates its ensure for some input, and each
// was "proven" before this fix through a contradiction between two bindings sharing one symbol:
//   - guard_leak: the outer guard `y > 0` (a range fact and a flow fact on `v_y`) met the inner
//     `y = 0 - x`;
//   - guard_leak_param: the inner `x = -3` met the whole-body return tree over the PARAMETER x;
//   - self_reference: `y: i64 = y + 1` reads the OUTER y, but was asserted as `v_y = v_y + 1`.
func TestSMTShadowedBindingDoesNotInheritFacts(t *testing.T) {
	cases := map[string]string{
		"guard_leak": `
def guard_leak(x: i64) -> i64:
    ensure result > 0
    y: i64 = x
    if y > 0:
        y: i64 = 0 - x
        return y
    return 1
`,
		"guard_leak_param": `
def guard_leak_param(x: i64) -> i64:
    ensure result > 0
    if x > 0:
        x: i64 = -3
        return x
    return 1
`,
		"self_reference": `
def self_reference(x: i64) -> i64:
    requires x > 0 and x < 100
    ensure result == 0
    y: i64 = x
    if x > 1:
        y: i64 = y + 1
        return y
    return 0
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			result := analyzeContractStrict(t, name+".elisa", src)
			if ensureFailuresFor(result.Errors(), name) == 0 {
				t.Fatalf("%s: the ensure is false for some input and must stay unproven; got: %v", name, result.Errors())
			}
		})
	}
}

// Shadowing does not cost proofs that are about the binding in scope: facts stated about the
// current binding (its own definition, guards on it, facts on unshadowed names) still discharge.
func TestSMTShadowingKeepsFactsAboutCurrentBinding(t *testing.T) {
	src := `
def inner_guard(x: i64) -> i64:
    ensure result > 0
    y: i64 = x
    if x > 0:
        y: i64 = x + 0
        return 1 if y <= 0
        return y
    return 1

def unshadowed_guard(x: i64, z: i64) -> i64:
    ensure result > 0
    if z > 0:
        x: i64 = 4
        return z
    return 1

def sibling_reuse(x: i64) -> i64:
    requires x > 0 and x < 100
    ensure result > 0
    if x > 50:
        t: i64 = x - 50
        return t
    t: i64 = x
    return t
`
	result := analyzeContractStrict(t, "shadowing_keeps.elisa", src)
	for _, fn := range []string{"inner_guard", "unshadowed_guard", "sibling_reuse"} {
		if ensureFailuresFor(result.Errors(), fn) != 0 {
			t.Fatalf("%s must still prove; got: %v", fn, result.Errors())
		}
	}
}

// SOUNDNESS: an ensure clause naming a parameter that a body local shadows at the return point
// must not be proven (or refuted) against the local. `g(x)` in the clause is g(param x); the
// return computes g(local x = 7). It was "proven": SMT symbols are keyed by spelling.
func TestEnsureClauseOverShadowedParamNotProven(t *testing.T) {
	src := `
def g(v: i64) -> i64:
    return v

def shadowed(x: i64) -> i64:
    ensure result == g(x)
    if x > 0:
        x: i64 = 7
        return g(x)
    return g(x)
`
	result := analyzeContractStrict(t, "shadow_ensure_call.elisa", src)
	if ensureFailuresFor(result.Errors(), "shadowed") != 1 {
		t.Fatalf("exactly the shadowed return must stay unproven; got: %v", result.Errors())
	}
}

// SOUNDNESS: a struct field's `where` refinement must not be discharged by the fact of a parameter
// that the value's name shadows. A proven assertion matched the instantiated goal by spelling, so
// `Positive{value: value}` with a loop's `value` took the refined parameter's `value > 0`.
func TestShadowedRefinedParamDoesNotDischargeFieldRefinement(t *testing.T) {
	cases := map[string]string{
		"loop_binding": `
struct Positive:
    value: i64 where value > 0

def loop_binding(value: i64 where value > 0, inputs: darray[i64]) -> i64:
    total: mutable i64 = 0
    for value in inputs |total|:
        item: Positive = Positive{value: value}
        total <- total + item.value
    return total
`,
		"nested_local": `
struct Positive:
    value: i64 where value > 0

def nested_local(value: i64 where value > 0, other: i64) -> i64:
    if other > 3:
        value: i64 = other - 10
        item: Positive = Positive{value: value}
        return item.value
    return 1
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			errs := strings.Join(analyzeContractStrict(t, name+".elisa", src).Errors(), "\n")
			if !strings.Contains(errs, "could not be proven statically") {
				t.Fatalf("%s: the shadowing value is unrefined and must not satisfy the field's refinement; got: %s", name, errs)
			}
		})
	}
}

// The parameter's own fact still discharges the field refinement where the name is not shadowed.
func TestRefinedParamStillDischargesFieldRefinement(t *testing.T) {
	src := `
struct Positive:
    value: i64 where value > 0

def unshadowed(value: i64 where value > 0) -> i64:
    item: Positive = Positive{value: value}
    return item.value
`
	if errs := analyzeContractStrict(t, "unshadowed.elisa", src).Errors(); len(errs) != 0 {
		t.Fatalf("the parameter's refinement proves the field's; got: %v", errs)
	}
}
