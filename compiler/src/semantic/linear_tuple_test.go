package semantic

import (
	"strings"
	"testing"
)

const linearTupleSource = `linear struct Token:
    id: i64

linear struct Two:
    a: Token
    b: Token
    note: i64

def make(id: i64) -> Token:
    Token{id: id}

def spend(token: Token) -> i64:
    id = token.id
    _ = move token
    id

def spend_both(two: Two) -> i64:
    spend(move two.a) + spend(move two.b)

def noted(two: Two&) -> i64:
    two.note

struct Log:
    lines: mutable darray[i64]

linear struct Session:
    token: Token
    lines: mutable darray[i64]

def checked(session: mutable Session&?, log: mutable Log&?, flag: bool) -> i64:
    can Abort.Panic:
        if flag and session != null and log != null:
            if session.lines.count > 0 and log.lines.count > 0:
                return session.lines[0] + log.lines[0]
        0

def first_line(logs: darray[Log]&) -> i64:
    can Abort.Panic:
        logs[0].lines[0] + logs[0].lines.count.i64()

`

// TestLinearValuesInTuples checks that a must-consume value keeps its obligation inside a
// tuple, and that `pair[0]`, `pair._0` and a named field are one place.
func TestLinearValuesInTuples(t *testing.T) {
	const consumed = `cannot be used: usage facts were consumed by argument to call "spend"`
	const dropped = "must be consumed before scope exit"
	for name, test := range map[string]struct{ body, refusal string }{
		"index twice":        {"pair = (make(4), 3)\n    spend(move pair[0]) + spend(move pair[0])", consumed},
		"index then member":  {"pair = (make(4), 3)\n    spend(move pair[0]) + spend(move pair._0)", consumed},
		"member then index":  {"pair = (make(4), 3)\n    spend(move pair._0) + spend(move pair[0])", consumed},
		"name then index":    {"pair: (token: Token, note: i64) = (make(4), 3)\n    spend(move pair.token) + spend(move pair[0])", consumed},
		"nested twice":       {"pair = ((make(4), 3), 2)\n    spend(move pair[0][0]) + spend(move pair[0][0])", consumed},
		"beside nested":      {"pair = ((make(4), 3), 2)\n    spend(move pair[0][0]) + pair[0][1] + pair._0._1", ""},
		"nested members":     {"pair = ((make(4), 3), 2)\n    spend(move pair._0._0) + pair._0._1", ""},
		"dropped":            {"pair = (make(4), 3)\n    pair[1]", dropped},
		"one of two dropped": {"pair = (make(4), make(5))\n    spend(move pair[0])", `"pair._1" ` + dropped},
		"dropped on a path":  {"pair = (make(4), 3)\n    if flag:\n        return 1\n    spend(move pair[0])", dropped},
		"consumed":           {"pair = (make(4), 3)\n    spend(move pair[0])", ""},
		"both consumed":      {"pair = (make(4), make(5))\n    spend(move pair[0]) + spend(move pair[1])", ""},
		"on every path":      {"pair = (make(4), 3)\n    if flag:\n        return spend(move pair._0)\n    spend(move pair[0])", ""},
		"the other part":     {"pair = (make(4), 3)\n    spend(move pair[0]) + pair[1] + pair._1", ""},
		"whole after a part": {"pair = (make(4), make(5))\n    used = spend(move pair[0])\n    again = move pair\n    spend(move again[1]) + used", consumed},
		"part after whole":   {"pair = (make(4), 3)\n    again = move pair\n    spend(move again[0]) + pair[1]", "cannot be used: usage facts were consumed"},
		"struct fields":      {"two = Two{a: make(4), b: make(5), note: 3}\n    spend(move two.a) + two.note + spend(move two.b)", ""},
		"struct field twice": {"two = Two{a: make(4), b: make(5), note: 3}\n    spend(move two.a) + spend(move two.a) + spend(move two.b)", consumed},
		"struct then whole":  {"two = Two{a: make(4), b: make(5), note: 3}\n    spend(move two.a) + spend_both(move two)", consumed},
		"method of a part":   {"two = Two{a: make(4), b: make(5), note: 3}\n    spend(move two.a) + two.noted() + spend(move two.b)", consumed},
		"plain tuple":        {"pair = (4, 3)\n    pair[0] + pair[0] + pair._0", ""},
	} {
		t.Run(name, func(t *testing.T) {
			checkLinearProgram(t, linearTupleSource+"def run(flag: bool) -> i64:\n    "+test.body+"\n", test.refusal)
		})
	}
}

// checkLinearProgram checks that source is accepted, or refused with words containing refusal.
func checkLinearProgram(t *testing.T, source, refusal string) {
	t.Helper()
	if refusal == "" {
		analyzeTreeTestSource(t, "linear.elisa", source)
		return
	}
	result := analyzeTreeTestSourceWithSemanticErrors(t, "linear.elisa", source)
	if errors := strings.Join(result.Errors(), "\n"); !strings.Contains(errors, refusal) {
		t.Fatalf("want a refusal containing %q, got: %s", refusal, errors)
	}
}
