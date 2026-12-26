package semantic

import (
	"strings"
	"testing"
)

const heldPartsSource = `struct Table:
    numbers: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []

struct Link:
    table: mutable Table&
    own: mutable darray[i64] = []
    given: darray[i64] = []

struct Reader:
    table: Table&
    own: mutable darray[i64] = []

struct Far:
    link: mutable Link

struct Walk:
    lists: mutable darray[darray[i64]] = []
    own: mutable darray[i64] = []

def linked(table: mutable Table&) -> Link:
    Link{table: table}

def put(link: mutable Link&, given: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        PUT

def put_twice(link: mutable Link&, given: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        near: mutable Link& = link
        put(near, given)

def put_own(link: mutable Link&, given: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        link.own <- given

def put_own_twice(link: mutable Link&, given: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        put_own(link, given)

def put_its(link: mutable Link&) -> void:
    can Memory.Allocate, Abort.Panic:
        link.table.numbers <- link.given

def use(given: darray[i64], table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        STATEMENT

def run(table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        given: darray[i64] = [1, 2]
        use(given, table)

def main() -> i64:
    0
`

func heldPartsProgram(put string, statements ...string) string {
	return strings.NewReplacer("PUT", put, "STATEMENT", strings.Join(statements, "\n        ")).Replace(heldPartsSource)
}

// A store behind a reference that a local holds lies where the reference points. The caller of
// `use` lends a list that ends before the table, so `use` must not keep it there, by whatever
// way the local came to the reference. What stays in the local's own storage is right.
func TestStoreFlowBehindAHeldReference(t *testing.T) {
	const link = "link: mutable Link = Link{table: table}"
	const both = "link: mutable Link = Link{table: table, given: given}"
	for name, test := range map[string]struct {
		refused    bool
		statements []string
	}{
		"a field":                      {true, []string{link, "link.table.numbers <- given"}},
		"a push":                       {true, []string{link, "link.table.lists.push(given)"}},
		"a local without a type":       {true, []string{"link = Link{table: table}", "link.table.numbers <- given"}},
		"a struct from a call":         {true, []string{"link: mutable Link = linked(table)", "link.table.numbers <- given"}},
		"a struct in a struct":         {true, []string{"far: mutable Far = Far{link: Link{table: table}}", "far.link.table.numbers <- given"}},
		"a local in a struct":          {true, []string{link, "far: mutable Far = Far{link: link}", "far.link.table.numbers <- given"}},
		"the reference taken out":      {true, []string{link, "near: mutable Table& = link.table", "near.numbers <- given"}},
		"a list of structs":            {true, []string{"links: mutable darray[Link] = [Link{table: table}]", "links[0].table.numbers <- given"}},
		"a struct pushed":              {true, []string{"links: mutable darray[Link] = []", "links.push(Link{table: table})", "links[0].table.numbers <- given"}},
		"each of a comprehension":      {true, []string{"links: mutable darray[Link] = [Link{table: table} for _ in 0..<2]", "for link in links:", "    link.table.lists.push(given)"}},
		"a tuple":                      {true, []string{"pair: (link: Link, count: i64) = (Link{table: table}, 1)", "pair.link.table.numbers <- given"}},
		"a callee":                     {true, []string{link, "put(link, given)"}},
		"a callee's callee":            {true, []string{link, "put_twice(link, given)"}},
		"a method":                     {true, []string{link, "link.put(given)"}},
		"both in one struct":           {true, []string{both, "link.table.numbers <- link.given"}},
		"both in one struct, a callee": {true, []string{both, "put_its(link)"}},
		"a list of the table":          {true, []string{"walk: mutable Walk = Walk{lists: table.lists}", "walk.lists[0] <- given"}},
		"such a list stored":           {true, []string{"walk: mutable Walk = Walk{}", "walk.lists <- table.lists", "walk.lists[0] <- given"}},

		"its own list":                  {false, []string{link, "link.own <- given"}},
		"its own list, from a call":     {false, []string{"link: mutable Link = linked(table)", "link.own <- given"}},
		"its own list, a callee":        {false, []string{link, "put_own(link, given)"}},
		"its own list, a callee's":      {false, []string{link, "put_own_twice(link, given)"}},
		"its own list beside a reader":  {false, []string{"reader: mutable Reader = Reader{table: table}", "reader.own <- given"}},
		"its own list beside the lists": {false, []string{"walk: mutable Walk = Walk{lists: table.lists}", "walk.own <- given"}},
		"a number":                      {false, []string{link, "link.table.numbers.push(given[0])"}},
		"a list of its own":             {false, []string{"walk: mutable Walk = Walk{own: [table.numbers.count.i64()]}", "walk.lists.push(given)"}},
	} {
		t.Run(name, func(t *testing.T) {
			source := heldPartsProgram("link.table.numbers <- given", test.statements...)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "held.elisa", source).Errors(), "\n")
			if refused := strings.Contains(errors, "call may store a value in region"); refused != test.refused || !test.refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
			}
		})
	}
}

// The same store, where the short-lived list belongs to the function that makes the call.
func TestCallStoresBehindAReferenceHeldByItsArgument(t *testing.T) {
	const link = "link: mutable Link = Link{table: table}"
	const given = "given: darray[i64] = [1, 2]"
	for name, test := range map[string]struct {
		refused    bool
		statements []string
	}{
		"a callee":                 {true, []string{given, link, "put(link, given)"}},
		"a callee's callee":        {true, []string{given, link, "put_twice(link, given)"}},
		"a method":                 {true, []string{given, "link: mutable Link = linked(table)", "link.put(given)"}},
		"both in one struct":       {true, []string{given, "link: mutable Link = Link{table: table, given: given}", "put_its(link)"}},
		"a list made for the call": {true, []string{link, "put(link, [1, 2])"}},
		"such a list of its own":   {false, []string{link, "put_own(link, [1, 2])"}},
		"the caller's list":        {false, []string{link, "put(link, lent)"}},
		"its own list":             {false, []string{given, link, "put_own(link, given)"}},
		"its own list, a callee":   {false, []string{given, link, "put_own_twice(link, given)"}},
		"a table of its own":       {false, []string{given, "mine: mutable Table = Table{}", "link: mutable Link = Link{table: &mine}", "put(link, given)"}},
	} {
		t.Run(name, func(t *testing.T) {
			source := strings.Replace(heldPartsProgram("link.table.numbers <- given", "0"), "def main() -> i64:", `def beside(table: mutable Table&, lent: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        `+strings.Join(test.statements, "\n        ")+`

def main() -> i64:`, 1)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "beside.elisa", source).Errors(), "\n")
			if refused := strings.Contains(errors, "behind a reference that argument 1 holds"); refused != test.refused || !test.refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
			}
		})
	}
}

// A view of an array in the function's own frame dangles behind the reference just the same.
func TestCallKeepsFrameStorageBehindAHeldReference(t *testing.T) {
	const program = `struct Table:
    mutable numbers: view[i64]
    lists: mutable darray[view[i64]] = []

struct Link:
    table: mutable Table&
    mutable label: view[i64]
    own: mutable darray[view[i64]] = []

def put(link: mutable Link&, given: view[i64]) -> void:
    link.table.numbers <- given

def name(link: mutable Link&, given: view[i64]) -> void:
    link.label <- given

def put_direct(table: mutable Table&, given: view[i64]) -> void:
    table.numbers <- given

def add(lists: mutable darray[view[i64]]&, given: view[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        lists.push(given)

def run(table: mutable Table&, lent: view[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        fixed: i64[3] = [1, 2, 3]
        link: mutable Link = Link{table: table, label: lent}
        STATEMENT

def main() -> i64:
    0
`
	for statement, refused := range map[string]bool{
		"put(link, fixed[:])":              true,
		"put_direct(link.table, fixed[:])": true,
		"add(link.table.lists, fixed[:])":  true,
		"put(link, lent)":                  false,
		"put_direct(link.table, lent)":     false,
		"name(link, fixed[:])":             false,
		"add(link.own, fixed[:])":          false,
	} {
		t.Run(statement, func(t *testing.T) {
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "frame.elisa", strings.Replace(program, "STATEMENT", statement, 1)).Errors(), "\n")
			if found := strings.Contains(errors, "call may store a reference to function-local storage"); found != refused || !refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", found, refused, errors)
			}
		})
	}
}

// A pattern takes a part out of an optional or a variant. The part comes from where the value
// came from, whether it is what is stored or where it is stored.
func TestStoreFlowThroughATestedPattern(t *testing.T) {
	const program = `struct Table:
    numbers: mutable darray[i64] = []

struct Holder:
    kept: darray[i64]? = null
    table: mutable Table&? = null

enum Some:
    Nothing
    List(parts: darray[i64])

struct Link:
    table: mutable Table&

def linked(table: mutable Table&) -> Link:
    Link{table: table}

def keep(table: mutable Table&, given: darray[i64]) -> void:
    can Memory.Allocate, Abort.Panic:
        STATEMENT

def run(table: mutable Table&) -> void:
    can Memory.Allocate, Abort.Panic:
        given: darray[i64] = [1, 2]
        keep(table, given)

def main() -> i64:
    0
`
	for name, test := range map[string]struct {
		refused    bool
		statements []string
	}{
		"an optional list":        {true, []string{"kept: darray[i64]? = given", "if kept is found:", "    table.numbers <- found"}},
		"an optional field":       {true, []string{"holder: Holder = Holder{kept: given}", "if holder.kept is found:", "    table.numbers <- found"}},
		"an optional in a loop":   {true, []string{"kept: darray[i64]? = given", "while kept is found:", "    table.numbers <- found", "    break"}},
		"a variant":               {true, []string{"some: Some = Some.List(given)", "if some is Some.List(parts):", "    table.numbers <- parts"}},
		"an optional reference":   {true, []string{"maybe: mutable Table&? = table", "if maybe is found:", "    found.numbers <- given"}},
		"such a reference held":   {true, []string{"holder: Holder = Holder{table: table}", "if holder.table is found:", "    found.numbers <- given"}},
		"a variant in a match":    {true, []string{"some: Some = Some.List(given)", "match some:", "    Some.List(parts): table.numbers <- parts", "    _: pass"}},
		"a call's result at once": {true, []string{"linked(table).table.numbers <- given"}},
		"a copy of its numbers":   {false, []string{"kept: darray[i64]? = given", "if kept is found:", "    table.numbers.extend(found)"}},
	} {
		t.Run(name, func(t *testing.T) {
			source := strings.Replace(program, "STATEMENT", strings.Join(test.statements, "\n        "), 1)
			errors := strings.Join(analyzeTreeTestSourceWithSemanticErrors(t, "tested.elisa", source).Errors(), "\n")
			if refused := strings.Contains(errors, "call may store a value in region"); refused != test.refused || !test.refused && errors != "" {
				t.Fatalf("refused: %v, want %v\n%s", refused, test.refused, errors)
			}
		})
	}
}

// Whether a callee stores behind the reference or beside it stands in its body alone. An edit of
// that body therefore makes an unchanged caller wrong.
func TestRetainedCallersFollowStoresBehindAHeldReference(t *testing.T) {
	statements := []string{"link: mutable Link = Link{table: table}", "put(link, given)"}
	refusals := updateMatchesFreshAnalysis(t, heldPartsProgram("link.own <- given", statements...),
		heldPartsProgram("link.own.extend(given)", statements...), heldPartsProgram("link.table.numbers <- given", statements...))
	if refusals[0] != 0 || refusals[1] != 0 || refusals[2] == 0 {
		t.Fatalf("refusals %v, want none, none and some", refusals)
	}
	beside := func(put string) string {
		return strings.Replace(heldPartsProgram(put, "0"), "        use(given, table)", "        link: mutable Link = Link{table: table}\n        put(link, given)", 1)
	}
	refusals = updateMatchesFreshAnalysis(t, beside("link.own <- given"), beside("link.table.numbers <- given"), beside("link.own <- given"))
	if refusals[0] != 0 || refusals[1] == 0 || refusals[2] != 0 {
		t.Fatalf("refusals beside the call %v, want none, some and none", refusals)
	}
}

// The names in a loop's bars are those that the loop changes. What its pattern binds comes from
// the value that it walks through.
func TestLoopCapturesAreNoSourceOfItsBinders(t *testing.T) {
	const program = `struct Table:
    numbers: mutable darray[i64] = []
    lists: mutable darray[darray[i64]] = []

struct Link:
    table: mutable Table&

def walk(table: mutable Table&, rows: darray[darray[i64]], links: darray[Link]) -> void:
    can Memory.Allocate, Abort.Panic:
        for row in rows |table|:
            table.numbers.push(row[0])
        for own in table.lists |table|:
            table.numbers.push(own[0])
        for link in links |table|:
            table.numbers.push(link.table.numbers[0])

def main() -> i64:
    0
`
	result := analyzeTreeTestSourceWithSemanticErrors(t, "captured.elisa", program)
	if errors := result.Errors(); len(errors) != 0 {
		t.Fatal(errors)
	}
	analyzer := result.analyzer
	for declaration := range analyzer.funcDeclSymbols {
		if declaration.Name != "walk" {
			continue
		}
		_, _, _, targets, _ := analyzer.storeScanTaint(declaration, 1, "table", map[storeScanKey]bool{})
		if targets["row"] || targets["link"] || !targets["own"] {
			t.Fatalf("parts of the table: %v, want own but neither row nor link", targets)
		}
	}
}
