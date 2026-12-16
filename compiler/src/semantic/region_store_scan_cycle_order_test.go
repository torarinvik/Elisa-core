package semantic

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// storeScanCycleSource is one call cycle of 26 functions: each step hands `relay` a source of its
// own and the report of its caller, `relay` hands both to `fill`, and `fill` calls the first
// step. The functions are dealt to workers one by one, so most steps scan `relay` and `fill`
// before, and some after, the worker at hand has analysed them. stored is what `fill` pushes into
// the report; call is how `relay` calls `fill`.
func storeScanCycleSource(stored, call string) string {
	const steps = 24
	var source strings.Builder
	fmt.Fprintf(&source, `module Demo:
    struct Source:
        names: mutable darray[sview]
        lines: mutable darray[u32]
        nested: mutable darray[darray[u32]]

    struct Row:
        line: u32
        first: usize

    struct Report:
        rows: mutable darray[Row]
        names: mutable darray[sview]
        nested: mutable darray[darray[u32]]

    def fill(source: Source&, report: mutable Report&, depth: usize, strict: bool = false) -> void can[Abort.Panic, Memory.Allocate]:
        for row in 0..<source.lines.count |source, report|:
            continue if strict and row >= source.names.count
            report.%s
        if depth > 0:
            step_0(report, depth - 1)

    def relay(source: Source&, report: mutable Report&, depth: usize) -> void can[Abort.Panic, Memory.Allocate]:
        %s
`, stored, call)
	for step := 0; step < steps; step++ {
		fmt.Fprintf(&source, `
    def step_%d(report: mutable Report&, depth: usize) -> void can[Abort.Panic, Memory.Allocate]:
        own: mutable Source = Source{names: [], lines: [], nested: []}
        own.lines.push(%d)
        own.nested.push([%d])
        relay(own, report, depth)
        if depth > 0:
            step_%d(report, depth - 1)
`, step, step, step, (step+1)%steps)
	}
	return source.String()
}

// storeScanCycleErrors analyses source under several deals of the cycle to workers and returns
// the errors, which must be the same for all of them.
func storeScanCycleErrors(t *testing.T, source string) []string {
	t.Helper()
	var first []string
	for index, deal := range []struct{ workers, chunk string }{{"1", "8"}, {"2", "1"}, {"3", "1"}, {"5", "1"}, {"4", "3"}, {"8", "1"}} {
		t.Setenv("ELISA_PARALLEL_BODIES", deal.workers)
		t.Setenv("ELISA_PARALLEL_SCC_CHUNK", deal.chunk)
		result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, "store_scan_cycle_order.elisa", source, AnalyzeOptions{})
		errors := []string{}
		for _, diagnostic := range result.Diagnostics {
			if diagnostic.Severity == DiagnosticSeverityError {
				errors = append(errors, fmt.Sprintf("%v: %s", diagnostic.Pos, diagnostic.Message))
			}
		}
		slices.Sort(errors)
		if index == 0 {
			first = errors
		} else if !slices.Equal(first, errors) {
			t.Fatalf("the verdict depends on the deal: serially %q, with %s workers and chunks of %s %q", first, deal.workers, deal.chunk, errors)
		}
	}
	return first
}

func TestStoreScanCycleAcceptsScalarRowsInEveryOrder(t *testing.T) {
	const scalars = "rows.push(Row{line: source.lines[row], first: report.rows.count})"
	for name, call := range map[string]string{
		"positional":                   "fill(source, report, depth, true)",
		"omitted default":              "fill(source, report, depth)",
		"labels in order":              "fill(source, report, depth, strict: true)",
		"labels out of order, default": "fill(depth: depth, report: report, source: source)",
		"on a receiver":                "source.fill(report, depth, true)",
		"on a receiver, with labels":   "source.fill(depth: depth, report: report)",
	} {
		t.Run(name, func(t *testing.T) {
			if errors := storeScanCycleErrors(t, storeScanCycleSource(scalars, call)); len(errors) != 0 {
				t.Fatalf("fill stores only scalars of its source, but: %q", errors)
			}
		})
	}
}

func TestStoreScanCycleRefusesEscapingStorageInEveryOrder(t *testing.T) {
	for name, call := range map[string]string{
		"positional":                   "fill(source, report, depth, true)",
		"labels out of order, default": "fill(depth: depth, report: report, source: source)",
		"on a receiver":                "source.fill(report, depth, true)",
		"on a receiver, with labels":   "source.fill(depth: depth, report: report)",
	} {
		t.Run(name, func(t *testing.T) {
			errors := storeScanCycleErrors(t, storeScanCycleSource("nested.push(source.nested[row])", call))
			if len(errors) == 0 || !strings.Contains(errors[0], "longer-lived storage") {
				t.Fatalf("every step stores a list of its own into its caller's report, but: %q", errors)
			}
		})
	}
}

// storeScanCycleRetainSource passes a view of each step's own array through relay to keep.
func storeScanCycleRetainSource(keep string) string {
	const steps = 24
	var source strings.Builder
	source.WriteString(keep + `

def relay(input: view[u8], depth: usize) -> void can[Global.Write]:
    if depth > 0:
        step_0(depth - 1) can Global.Write
    keep(input) can Global.Write
`)
	for step := 0; step < steps; step++ {
		fmt.Fprintf(&source, `
def step_%d(depth: usize) -> void can[Global.Write]:
    local: u8[4] = [1, 2, 3, 4]
    relay(local[0:1], depth) can Global.Write
    if depth > 0:
        step_%d(depth - 1) can Global.Write
`, step, (step+1)%steps)
	}
	return source.String()
}

func TestStoreScanCycleRefusesRetainedViewInEveryOrder(t *testing.T) {
	for name, keep := range map[string]string{
		"opaque": "extern keep(input: view[u8]) -> void can[Global.Write]",
		"stores into a global": `global mutable kept: view[u8]? = null

def keep(input: view[u8]) -> void can[Global.Write]:
    kept <- input`,
	} {
		t.Run(name, func(t *testing.T) {
			errors := storeScanCycleErrors(t, storeScanCycleRetainSource(keep))
			if len(errors) == 0 || !strings.Contains(errors[0], "function-local storage in a global") {
				t.Fatalf("every step hands keep a view of its own array, but: %q", errors)
			}
		})
	}
}
