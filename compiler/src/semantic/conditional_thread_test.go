package semantic

import "testing"

const conditionalThreadPrelude = `struct Table:
    count: mutable i64

def add(n: i64, table: lmut Table) -> void:
    table.count <- table.count + n

def read_only(table: Table) -> void:
    pass
`

func TestConditionalThreadFreeCall(t *testing.T) {
	analyzeTreeTestSource(t, "conditional_thread.elisa", conditionalThreadPrelude+`
def choose(a: bool, b: bool, table: lmut Table) -> void:
    table <-
        if a:
            add(1, table)
        elif b:
            add(2, table)
        else:
            add(4, table)
`)
}

func TestConditionalThreadRejectsUnrelatedMutation(t *testing.T) {
	requireOneErrorContaining(t, conditionalThreadPrelude+`
def choose(a: bool, table: lmut Table, other: lmut Table) -> void:
    table <-
        if a:
            add(1, other)
            add(2, table)
        else:
            add(4, table)
`, `value block may not mutate the outer binding "other"`)
}

func TestConditionalThreadRequiresEveryBranchToMutate(t *testing.T) {
	requireOneErrorContaining(t, conditionalThreadPrelude+`
def choose(a: bool) -> void:
    table: mutable Table = Table{count: 0}
    table <-
        if a:
            add(1, table)
        else:
            read_only(table)
`, "cannot assign void")
}

func TestConditionalThreadPermissionGrant(t *testing.T) {
	analyzeTreeTestSource(t, "conditional_permission.elisa", conditionalThreadPrelude+`
def choose(a: bool, table: lmut Table) -> void can[Global{Read,Write}]:
    table <-
        if a:
            add(1, table) can Global{Read,Write}
        else:
            add(2, table) can Global{Read,Write}
`)
}
