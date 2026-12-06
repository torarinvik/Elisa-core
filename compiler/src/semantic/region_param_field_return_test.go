//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A borrow reached through a field of an unannotated reference parameter lives in the
// caller's implicit `__rg_<param>` region; a region-less return type erases that tie.
// A view of an inline array reached through a reference parameter points into the
// caller's referent, so `f(&local)` must not return it past the caller's frame.

func TestUnannotatedRefParamReturnRejected(t *testing.T) {
	cases := map[string]struct{ source, want string }{
		"field_view": {`struct Mod:
    bits: mutable darray[u8]

def f(m: mutable Mod&) -> view[u8]:
    return m.bits[0:1]
`, `value tied to region parameter "__rg_m" cannot be returned with a region-less type`},
		"stored_borrow": {`def leak(values: darray[i64]&, holder: mutable darray[darray[i64]&]) -> darray[darray[i64]&]:
    holder.push(values)
    return holder
`, `value tied to region parameter "__rg_holder" cannot be returned with a region-less type`},
		"frame_array_through_reference": {`def f(a: u8[4]&) -> view[u8]:
    return a[0:2]

def g() -> view[u8]:
    local: u8[4] = [1.u8(), 2.u8(), 3.u8(), 4.u8()]
    return f(&local)
`, "contains a reference into function-local storage"},
	}
	for name, c := range cases {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "ref_param_return_"+name+".elisa", c.source)
		joined := strings.Join(result.Errors(), "\n")
		if !strings.Contains(joined, c.want) {
			t.Fatalf("%s: want %q, got: %s", name, c.want, joined)
		}
	}
}

func TestUnannotatedRefParamReturnAccepted(t *testing.T) {
	cases := map[string]string{
		"declared_tie": `struct Mod:
    bits: mutable darray[u8]

def f[@r](m: mutable Mod& @r) -> view[u8] @r:
    return m.bits[0:1]
`,
		"stored_view_field": `struct A:
    owner: sview

def name_of(a: A&) -> sview:
    return a.owner
`,
		"linear_parameter": `struct T:
    text: mutable darray[u8]

def f(table: lmut T) -> sview:
    return table.text.as_sview()
`,
		"forward_parameter": `def f(m: mutable darray[u8]&) -> view[u8]:
    return m[0:1]
`,
		"stored_borrow_declared": `def keep[@r](values: darray[i64]& @r, holder: mutable darray[darray[i64]&] @r) -> darray[darray[i64]&] @r:
    holder.push(values)
    return holder
`,
		"scalar_read_through_reference": `def f(a: u8[4]&) -> u8:
    v: view[u8] = a[0:2]
    return v[0]

def g() -> u8:
    local: u8[4] = [1.u8(), 2.u8(), 3.u8(), 4.u8()]
    return f(&local)
`,
	}
	for name, source := range cases {
		result := analyzeFunctionAnalysisTestSource(t, "ref_param_return_ok_"+name+".elisa", source)
		if errs := result.Errors(); len(errs) != 0 {
			t.Fatalf("%s: must be allowed, got: %s", name, strings.Join(errs, "\n"))
		}
	}
}
