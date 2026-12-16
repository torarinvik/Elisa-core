package semantic

import "testing"

const programResultPrelude = `global region source

struct Row:
    value: i64

struct Holder:
    rows: mutable darray[Row]

struct Table:
    rows: mutable darray[Row] @source

def made(rows: darray[Row]) -> darray[Row]:
    can Memory.Allocate:
        result: mutable darray[Row] = []
        for row in rows |result|:
            result.push(row)
        return result

def maybe(rows: darray[Row]) -> darray[Row]?:
    can Memory.Allocate:
        return made(rows) if rows.count > 0 else null

def held(rows: darray[Row]) -> Holder:
    can Memory.Allocate:
        return Holder{rows: made(rows)}

def counted(rows: darray[Row]) -> (rows: darray[Row], count: i64):
    can Memory.Allocate:
        return (made(rows), 3)

def placed(rows: darray[Row]) -> (rows: darray[Row], count: i64) @source:
    can Memory.Allocate:
        result: darray[Row] @source = made(rows)
        return (result, 3)

enum Choice:
    Some(rows: darray[Row])
    Nothing

def chosen(rows: darray[Row]) -> Choice:
    can Memory.Allocate:
        return Choice.Some(made(rows))

def kept(rows: darray[Row]) -> darray[Row] @source:
    can Memory.Allocate:
`

// docs/128 section 5: a call whose result goes to a program-lived destination allocates there.
// A local without a region takes the result from the caller's region instead, so it may not be
// kept, whichever aggregate carries it there.
func TestProgramLivedCallResults(t *testing.T) {
	const refused = `value in region "__region_auto" is stored into longer-lived region "source"`
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"returned", "        return made(rows)\n", nil},
		{"optional", "        return get maybe(rows) else made(rows)\n", nil},
		{"matched", "        return match rows.count:\n            0: made(rows)\n            _: made(rows)\n", nil},
		{"field", "        return held(rows).rows\n", nil},
		{"stored_optional", "        table: mutable Table = Table{rows: []}\n        table.rows <- get maybe(rows) else made(rows)\n        return table.rows\n", nil},
		{"named_by_the_callee", "        both = placed(rows)\n        return both.rows\n", nil},
		{"through_a_local", "        result = made(rows)\n        return result\n", []string{refused}},
		{"through_a_struct", "        both = held(rows)\n        return both.rows\n", []string{refused}},
		{"through_a_tuple", "        result, count = counted(rows)\n        return result\n", []string{refused}},
		{"through_an_optional", "        found = maybe(rows)\n        return get found else made(rows)\n", []string{refused}},
		{"match_binder", "        return match chosen(rows):\n            Choice.Some(found): found\n            Choice.Nothing: made(rows)\n", nil},
		{"through_a_matched_local", "        choice = chosen(rows)\n        return match choice:\n            Choice.Some(found): found\n            Choice.Nothing: made(rows)\n", []string{refused}},
		{"through_a_match_statement", "        match chosen(rows):\n            Choice.Some(found):\n                return found\n            Choice.Nothing:\n                return made(rows)\n", []string{refused}},
		{"through_an_optional_match", "        match maybe(rows):\n            null:\n                return made(rows)\n            found:\n                return found\n", []string{refused}},
		{"through_a_condition", "        choice = chosen(rows)\n        if choice is Choice.Some(found):\n            return found\n        return made(rows)\n", []string{refused}},
		{"through_a_conditional", "        choice = chosen(rows)\n        return found if choice is Choice.Some(found) else made(rows)\n", []string{refused}},
		{"through_a_conditional_local", "        result = made(rows)\n        return result if rows.count > 3 else made(rows)\n", []string{refused}},
		{"through_an_assignment", "        both: mutable Holder = Holder{rows: []}\n        both <- held(rows)\n        return both.rows\n", []string{refused}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, tt.name+".elisa", programResultPrelude+tt.body)
			expectErrorLines(t, result.Errors(), tt.want)
		})
	}
}
