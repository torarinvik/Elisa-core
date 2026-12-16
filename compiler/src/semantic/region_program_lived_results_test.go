package semantic

import (
	"strings"
	"testing"
)

// programLivedHelperSource is a module whose helper fills local bytes and ends with result; add
// stores what the helper returns in a container that outlives both.
func programLivedHelperSource(result string) string {
	return `global region source

module Names:
    public:
        struct Table:
            rows: darray[sview @source]

        enum Pick:
            Some(usize)
            Nothing

        error Lost:
            Missing

        def pick(place: sview) -> Pick:
            return Pick.Some(place.len)

        def find(bytes: darray[u8]&, table: mutable Table&) -> sview @source error[Lost]:
            can Memory.Allocate, Abort.Panic:
                raise Lost.Missing if bytes.count == 0
                return keep(bytes, table)

        def keep(bytes: darray[u8]&, table: mutable Table&) -> sview @source:
            can Memory.Allocate, Abort.Panic:
                return table.rows[bytes.count % table.rows.count]

        def echo(bytes: darray[u8]&) -> sview:
            return bytes.as_sview()

        def mark_of(place: sview, table: mutable Table&) -> sview @source:
            can Memory.Allocate, Abort.Panic:
                spelled: mutable darray[u8] = []
                spelled.extend(place)
                ` + strings.ReplaceAll(result, "\n", "\n                ") + `

        def add(place: sview, marks: mutable darray[sview]&, table: mutable Table&) -> void:
            can Memory.Allocate, Abort.Panic:
                mark: sview @source = mark_of(place, table)
                marks.push(mark)

        def outer(marks: mutable darray[sview]&, table: mutable Table&) -> void:
            can Memory.Allocate, Abort.Panic:
                held: mutable darray[sview] = []
                held.extend(marks)
                add("x", held, table)
                for name in held |marks|:
                    marks.push(name)
`
}

func regionErrors(t *testing.T, name, source string) []string {
	t.Helper()
	result := analyzeFunctionAnalysisTestSourceWithOptionsAllowingDiagnostics(t, name, source, AnalyzeOptions{})
	var errors []string
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Severity == DiagnosticSeverityError {
			errors = append(errors, diagnostic.Message)
		}
	}
	return errors
}

// A declared program-lived result says where the returned bytes live, whatever local the helper
// passed to the call that found them: the caller's containers keep their region tracking.
func TestHelperWithProgramLivedResultIsAccepted(t *testing.T) {
	for name, result := range map[string]string{
		"call":         "return keep(spelled, table)",
		"tail":         "keep(spelled, table)",
		"binding":      "kept = keep(spelled, table)\nreturn kept",
		"conditional":  `return keep(spelled, table) if place.len > 3 else ""`,
		"match":        "kept: sview @source = match place.len:\n    3: keep(spelled, table)\n    _: table.rows[0]\nreturn kept",
		"match_binder": "kept: sview @source = match pick(place):\n    Pick.Nothing: \"\"\n    Pick.Some(count): table.rows[count]\nreturn kept",
		"catch":        "kept: sview @source = catch find(spelled, table):\n    found: found\n    Lost.Missing: table.rows[0]\nreturn kept",
		"value_block":  "kept: sview @source =\n    count: usize = place.len\n    table.rows[count]\nreturn kept",
	} {
		t.Run(name, func(t *testing.T) {
			if errors := regionErrors(t, name+".elisa", programLivedHelperSource(result)); len(errors) != 0 {
				t.Fatalf("safe helper refused: %v", errors)
			}
		})
	}
}

// The declaration is a promise the helper's own body must keep, on every branch that can yield
// the result.
func TestHelperReturningItsOwnBytesIsRefused(t *testing.T) {
	const keep, echo = "keep(spelled, table)", "echo(spelled)"
	for name, result := range map[string]string{
		"view":               "return spelled.as_sview()",
		"call":               "return " + echo,
		"binding":            "kept: sview = " + echo + "\nreturn kept",
		"conditional_first":  "return " + echo + " if place.len > 3 else " + keep,
		"conditional_second": "return " + keep + " if place.len > 3 else " + echo,
		"nested_conditional": "return " + keep + " if place.len > 3 else (" + keep + " if place.len > 2 else " + echo + ")",
		"typed_conditional":  "kept: sview @source = " + keep + " if place.len > 3 else " + echo + "\nreturn kept",
		"untyped_branches":   "kept = " + keep + " if place.len > 3 else " + echo + "\nreturn kept",
		"match_first":        "kept: sview @source = match place.len:\n    3: " + echo + "\n    _: " + keep + "\nreturn kept",
		"match_second":       "kept: sview @source = match place.len:\n    3: " + keep + "\n    _: " + echo + "\nreturn kept",
		"match_statements":   "kept: sview @source = match place.len:\n    3: table.rows[0]\n    _:\n        own: sview = " + echo + "\n        own\nreturn kept",
		"match_binder":       "kept: sview @source = match pick(place):\n    Pick.Nothing: table.rows[0]\n    Pick.Some(count): " + echo + "\nreturn kept",
		"catch_success":      "kept: sview @source = catch find(spelled, table):\n    found: " + echo + "\n    Lost.Missing: table.rows[0]\nreturn kept",
		"catch_error":        "kept: sview @source = catch find(spelled, table):\n    found: found\n    Lost.Missing: " + echo + "\nreturn kept",
		"value_block":        "kept: sview @source =\n    count: usize = place.len\n    " + echo + "\nreturn kept",
	} {
		t.Run(name, func(t *testing.T) {
			errors := regionErrors(t, name+".elisa", programLivedHelperSource(result))
			if len(errors) != 1 || !strings.Contains(errors[0], `longer-lived region "source"`) {
				t.Fatalf("want one refusal of bytes that die before region source, got: %q", errors)
			}
		})
	}
}

// Only the elements of this result are program-lived. Its arrays are built for the caller, so the
// function still allocates them in the caller's region.
func TestTupleHoldingCallerArrayOfProgramLivedViewsIsAccepted(t *testing.T) {
	errors := regionErrors(t, "caller_array.elisa", `global region source

def names(first: sview @source) -> (found: bool, names: darray[sview @source]):
    can Memory.Allocate, Abort.Panic:
        result: mutable darray[sview @source] = []
        result.push(first)
        return (true, result)
`)
	if len(errors) != 0 {
		t.Fatalf("array built for the caller refused: %v", errors)
	}
}
