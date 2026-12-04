package semantic

import (
	"strings"
	"testing"
)

const conditionalMoveGuard = `linear struct Guard:
    active: bool

def make() -> Guard:
    return Guard{active: true}

def release(g: Guard) -> void:
    _ = move g
`

// A conditional expression given to a local runs one branch, so it moves only that branch's
// value. A value only the other branch moves is still owed on the path that ran.
func TestConditionalMoveIntoLocalConsumesOnlyItsBranch(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "conditional_move_into_local.elisa", conditionalMoveGuard+`
def pick(wide: bool) -> void:
    first: Guard = make()
    second: Guard = make()
    held: Guard = (move first) if wide else (move second)
    release(move held)
`)
	all := strings.Join(result.Errors(), "\n")
	for _, name := range []string{`"first"`, `"second"`} {
		if !strings.Contains(all, "linear value "+name+" must be consumed before scope exit") {
			t.Fatalf("expected %s to be owed after the conditional; got: %s", name, all)
		}
	}
}

// A branch that a constant condition never runs moves nothing.
func TestConditionalMoveSkipsTheBranchAConstantConditionNeverRuns(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "conditional_move_constant.elisa", conditionalMoveGuard+`
def pick() -> void:
    first: Guard = make()
    second: Guard = make()
    held: Guard = (move first) if true else (move second)
    release(move held)
`)
	all := strings.Join(result.Errors(), "\n")
	if !strings.Contains(all, `linear value "second" must be consumed before scope exit`) {
		t.Fatalf("expected the value of the branch that never runs to be owed; got: %s", all)
	}
	if strings.Contains(all, `"first"`) {
		t.Fatalf("the branch that runs moves its value; got: %s", all)
	}
}

// Both branches moving the same value consume it on every path.
func TestConditionalMoveOfOneValueOnBothBranchesIsClean(t *testing.T) {
	analyzeTreeTestSource(t, "conditional_move_both_branches.elisa", conditionalMoveGuard+`
def pick(wide: bool) -> void:
    first: Guard = make()
    second: Guard = make()
    held: Guard = (move first) if wide else (move first)
    release(move held)
    release(move second)
`)
}

// A block branch moves its tail from its own state: a value its statements consumed stays
// consumed and a local it declared is its own, so neither is owed after the conditional.
func TestConditionalMoveOfBlockBranchTailsStartsFromEachBranch(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "conditional_move_block_branches.elisa", conditionalMoveGuard+`
def renew(g: Guard) -> Guard:
    release(move g)
    make()

def pick(token: Guard, flag: bool) -> void:
    chosen: Guard =
        if flag:
            raised: Guard = renew(move token)
            move raised
        else:
            move token
    release(move chosen)
`)
	if all := strings.Join(result.Errors(), "\n"); strings.Contains(all, "must be consumed before scope exit") {
		t.Fatalf("expected every value consumed on both paths; got: %s", all)
	}
}

// A value a block branch's tail moves and the other branch keeps is still owed on that path.
func TestConditionalMoveOfBlockBranchTailsKeepsTheOtherBranchsValue(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "conditional_move_block_branch_leak.elisa", conditionalMoveGuard+`
def pick(first: Guard, second: Guard, flag: bool) -> void:
    chosen: Guard =
        if flag:
            count: u32 = 1
            move first
        else:
            move second
    release(move chosen)
`)
	all := strings.Join(result.Errors(), "\n")
	for _, name := range []string{`"first"`, `"second"`} {
		if !strings.Contains(all, "linear value "+name+" must be consumed before scope exit") {
			t.Fatalf("expected %s to be owed after the conditional; got: %s", name, all)
		}
	}
}
