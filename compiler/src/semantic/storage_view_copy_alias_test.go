package semantic

import (
	"strings"
	"testing"
)

// A shallow darray copy shares the original's buffer but grows in its own arena. Growing the
// copy can move the shared base, so a view of the original is stale afterwards even when the
// original was given a reserve_commit backing, whichever way the binding spells `mutable`.
func TestStorageViewStaleAfterGrowthThroughCopy(t *testing.T) {
	cases := map[string]string{
		"mutable_in_type": `def f() -> i64:
    source: mutable darray[u8] = [65.u8()]
    alias: mutable darray[u8] = source
    view: sview = source.as_sview()
    alias.push(67.u8())
    return view[0].i64()
`,
		"mutable_binding": `def f() -> i64:
    mutable source: darray[u8] = [65.u8()]
    mutable alias: darray[u8] = source
    view: sview = source.as_sview()
    alias.push(67.u8())
    return view[0].i64()
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "copy_alias_"+name+".elisa", src)
			all := strings.Join(result.Errors(), "\n")
			if !strings.Contains(all, `"view" cannot be used: storage dependency facts were invalidated by darray push of alias`) {
				t.Fatalf("expected growth through the copy to invalidate the view, got:\n%s", all)
			}
		})
	}
}
