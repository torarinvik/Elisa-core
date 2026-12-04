package semantic

import (
	"strings"
	"testing"
)

// A value-position match arm's last expression is the arm's value, so a bare `move token`
// there moves the token into the destination, on one-line arms and block arms alike.
func TestMatchArmMoveTailIsTheArmsValue(t *testing.T) {
	analyzeTreeTestSource(t, "match_arm_move_tail.elisa", conditionalMoveGuard+`
def pick(token: Guard, choice: u32) -> void:
    chosen: Guard =
        match choice:
            1:
                spare: u32 = 1
                move token
            _: move token
    release(move chosen)
`)
}

// Each arm moves its tail from its own state: a value its statements consumed stays consumed
// and a local it declared is its own, so neither is owed after the match.
func TestMatchArmMoveTailsStartFromEachArm(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "match_arm_move_each_arm.elisa", conditionalMoveGuard+`
def renew(g: Guard) -> Guard:
    release(move g)
    make()

def pick(token: Guard, choice: u32) -> void:
    chosen: Guard =
        match choice:
            1:
                raised: Guard = renew(move token)
                move raised
            _:
                move token
    release(move chosen)
`)
	if all := strings.Join(result.Errors(), "\n"); all != "" {
		t.Fatalf("expected every value consumed on every arm; got: %s", all)
	}
}

// A value one arm's tail moves and another arm keeps is still owed on that arm's path.
func TestMatchArmMoveTailKeepsTheOtherArmsValue(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "match_arm_move_leak.elisa", conditionalMoveGuard+`
def pick(first: Guard, second: Guard, choice: u32) -> void:
    chosen: Guard =
        match choice:
            1:
                count: u32 = 1
                move first
            _:
                move second
    release(move chosen)
`)
	all := strings.Join(result.Errors(), "\n")
	for _, name := range []string{`"first"`, `"second"`} {
		if !strings.Contains(all, "linear value "+name+" must be consumed before scope exit") {
			t.Fatalf("expected %s to be owed after the match; got: %s", name, all)
		}
	}
}

// A match statement's arm gives no value, so a bare move ending it still throws the value
// away and is refused.
func TestMatchStatementArmBareMoveIsRefused(t *testing.T) {
	result := analyzeTreeTestSourceWithSemanticErrors(t, "match_statement_arm_move.elisa", conditionalMoveGuard+`
def drop(token: Guard, choice: u32) -> void:
    match choice:
        1:
            release(move token)
        _:
            move token
`)
	if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "a bare `move` statement discards the moved value") {
		t.Fatalf("expected the match statement arm's bare move to be refused; got: %s", all)
	}
}
