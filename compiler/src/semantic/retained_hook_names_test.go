package semantic

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The name of a hook holds its line. An edit above it must leave the old name nowhere, and give
// the names of a fresh analysis, also where one hook moves to the place of another.
func TestAnUpdateRenamesHooksThatMove(t *testing.T) {
	const span = "struct Span:\n    value: i64\n\nstruct Other:\n    value: i64\n\n"
	const hooks = "def __cast__(value: Span) -> i64:\n    return value.value\n\ndef __cast__(value: Other) -> i64:\n    return value.value + 1\n\ndef Span(value: i64) -> Span:\n    return Span{value}\n\n"
	const user = "def used(value: i64) -> i64:\n    built: Span = Span(value)\n    other: Other = Other{value}\n    return built.i64() + other.i64()\n"
	lines := func(count int) string { return "#line 1 main.elisa\n" + strings.Repeat("# a line\n", count) }
	options := AnalyzeOptions{}
	source := lines(0) + span + hooks + user
	_, state := AnalyzeRetained(retainedParse(t, source), retainedParse(t, source), []byte(source), options)
	for step, after := range []string{
		lines(1) + span + hooks + user,
		lines(4) + span + hooks + user,
		lines(4) + span + hooks + strings.Replace(user, "other.i64()", "other.i64() + 1", 1),
		lines(0) + span + hooks + user,
	} {
		before := map[string]bool{}
		for _, symbol := range state.a.funcDeclSymbols {
			before[symbol.Name] = true
		}
		updated, err := state.Update(retainedParse(t, after), retainedParse(t, after), []byte(after))
		if err != nil {
			t.Fatalf("step %d fell back: %v", step, err)
		}
		fresh := AnalyzeWithOptions(retainedParse(t, after), options)
		names := func(a *Analyzer) map[string]string {
			out := map[string]string{}
			for fn, symbol := range a.funcDeclSymbols {
				out[fmt.Sprintf("%s at %d", fn.Name, fn.Pos().Line)] = symbol.Name
			}
			return out
		}
		got, want := names(state.a), names(fresh.analyzer)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("step %d names %v, a fresh analysis %v", step, got, want)
		}
		for _, name := range want {
			delete(before, name)
			if updated.GlobalScope.Symbols[name] == nil || state.a.functionTypes[name] == nil {
				t.Errorf("step %d does not know %s by its name", step, name)
			}
		}
		// Neither says what a name stands for: a report of the update, and a memo of where a
		// name may be looked up.
		state.LastStats = RetainedUpdateStats{}
		clear(state.a.visibleCandidates.byName)
		for name := range before {
			if where := whereHeld(reflect.ValueOf(state), name, "state", map[uintptr]bool{}); where != "" {
				t.Errorf("step %d keeps the old name %s at %s", step, name, where)
			}
		}
		if got, want := retainedDiagnostics(updated), retainedDiagnostics(fresh); got != want {
			t.Errorf("step %d reports\n%s\na fresh analysis reports\n%s", step, got, want)
		}
	}
}

// whereHeld finds a string that names wanted in anything that value reaches.
func whereHeld(value reflect.Value, wanted, path string, seen map[uintptr]bool) string {
	switch value.Kind() {
	case reflect.String:
		if strings.Contains(value.String(), wanted) {
			return path
		}
	case reflect.Pointer:
		if value.IsNil() || seen[value.Pointer()] {
			return ""
		}
		seen[value.Pointer()] = true
		return whereHeld(value.Elem(), wanted, path, seen)
	case reflect.Interface:
		if !value.IsNil() {
			return whereHeld(value.Elem(), wanted, path, seen)
		}
	case reflect.Struct:
		for i := range value.NumField() {
			if where := whereHeld(value.Field(i), wanted, path+"."+value.Type().Field(i).Name, seen); where != "" {
				return where
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			if where := whereHeld(value.Index(i), wanted, path+"[]", seen); where != "" {
				return where
			}
		}
	case reflect.Map:
		for entries := value.MapRange(); entries.Next(); {
			if where := whereHeld(entries.Key(), wanted, path+" key", seen); where != "" {
				return where
			}
			if where := whereHeld(entries.Value(), wanted, path+"[]", seen); where != "" {
				return where
			}
		}
	}
	return ""
}
