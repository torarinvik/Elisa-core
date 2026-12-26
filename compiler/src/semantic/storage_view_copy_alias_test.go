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

func TestStorageViewForwardedProgramReference(t *testing.T) {
	const source = `global region source
extern sview(value: cstr, start: i64, end: i64) -> sview
struct Reader:
    source: u8& @source
    items: mutable darray[i32]
def first(source: u8&, end: usize) -> sview?:
    return null if end == 0
    trusted Unsafe.PointerCast:
        return source[0:end]
def empty() -> sview can[Unsafe.RawExtern]:
    sview("", 0, 0)
def text(source: u8&, end: usize) -> sview can[Unsafe.RawExtern]:
    get first(source, end) else empty()
def read(reader: Reader&, end: usize) -> sview can[Unsafe.RawExtern]:
    text(reader.source, end)
def use(reader: mutable Reader&, end: usize) -> sview can[Memory.Allocate, Abort.Panic, Unsafe.RawExtern]:
    value = read(reader, end)
    reader.items.push(42)
    value
`
	analyzeFunctionAnalysisTestSource(t, "forwarded.elisa", source)
}

// A list of views read out of another list grows by itself: that moves neither the views' bytes nor
// the list they came from. Growing the storage they view, or a list that shares the holder's
// buffer, still makes them stale.
func TestGrowingAListOfViewsKeepsTheViews(t *testing.T) {
	const program = `struct Labels:
    names: mutable darray[sview]
    lines: mutable darray[i64]

struct Table:
    labels: mutable Labels

def labels_at(line: i64, table: mutable Table&) -> darray[sview] can[Abort.Panic, Memory.Allocate]:
    labels: Labels& = &table.labels
    result: mutable darray[sview] = []
    for row in 0..<labels.lines.count |labels, line, result|:
        result.push(labels.names[row]) if labels.lines[row] == line
    return result

def chosen(table: mutable Table&, text: mutable darray[u8]&) -> usize can[Abort.Panic, Memory.Allocate]:
    labels: darray[sview] = labels_at(1, table)
    window: mutable darray[sview] = []
    window.push(labels[0])
    CHANGE
    return window.count
`
	const stale = "cannot be used: storage dependency facts were invalidated by darray push of "
	for change, message := range map[string]string{
		"window.push(labels[1])": "",
		"for index in 0..<4 |window|:\n        window.push(labels[index.usize()])":                                               "",
		"window.push(text.as_sview())\n    window.push(labels[1])":                                                               "",
		"window.push(text.as_sview())\n    text.push(1)":                                                                         `"window" ` + stale + "text",
		"shared: mutable darray[sview] = window\n    seen: sview& = &window[0]\n    shared.push(labels[1])\n    return seen.len": `"seen" ` + stale + "shared",
	} {
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "window.elisa", strings.Replace(program, "CHANGE", change, 1), AnalyzeOptions{})
		all := strings.Join(result.Errors(), "\n")
		if message == "" && all != "" || !strings.Contains(all, message) {
			t.Errorf("%s: got %q, want %q", change, all, message)
		}
	}
}
