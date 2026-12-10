package semantic

import (
	"strings"
	"testing"
)

// Diagnostics spell types as the source does: compiler-inferred regions and the
// instance identity of a fresh shape are internal and never printed.
func TestDiagnosticTypeStringHidesCompilerNames(t *testing.T) {
	cases := []struct {
		name string
		got  Type
		want string
	}{
		{
			name: "fresh shape prints its declared name",
			got:  &DArrayType{Elem: &BuiltinType{Name: "i32"}, Shape: &FreshShape{Scope: "scope", ID: 2, Label: "shape_after"}},
			want: "darray[i32, shape_after]",
		},
		{
			name: "inferred allocation region is not spelled",
			got:  &RefType{Elem: &BuiltinType{Name: "i64"}, Mutable: true, Region: "__auto_271"},
			want: "mutable i64&",
		},
		{
			name: "implicit parameter region is not spelled",
			got:  &RefType{Elem: &BuiltinType{Name: "i64"}, Region: "__rg_xs"},
			want: "i64&",
		},
		{
			name: "declared region is spelled",
			got:  &RefType{Elem: &BuiltinType{Name: "i64"}, Region: "r"},
			want: "i64& @r",
		},
	}
	for _, tc := range cases {
		if got := diagnosticTypeString(tc.got); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A parameter's implicit region names the parameter, without the suffix that avoids a
// collision with a declared region; a declared region under that spelling is not implicit.
func TestImplicitParameterRegionOwner(t *testing.T) {
	declared := []string{"__rg_diags", "__rg_diags_1"}
	inferred := []string{"__rg_diags_1"}
	if got, ok := implicitParameterRegionOwner("__rg_diags_1", declared, inferred); !ok || got != "diags" {
		t.Fatalf("collision-suffixed binder: got %q, %v", got, ok)
	}
	if _, ok := implicitParameterRegionOwner("__rg_diags", declared, inferred); ok {
		t.Fatalf("a declared region parameter must not be treated as implicit")
	}
	if got, ok := implicitParameterRegionOwner("__rg_seed", nil, nil); !ok || got != "seed" {
		t.Fatalf("implicit binder: got %q, %v", got, ok)
	}
}

// mentionsUninferredRegion reports a call whose region binding could not be inferred,
// for a declared region parameter or a parameter's implicit region.
func mentionsUninferredRegion(diagnostics string) bool {
	return strings.Contains(diagnostics, "cannot infer region parameter") || strings.Contains(diagnostics, "cannot infer the region of parameter")
}
