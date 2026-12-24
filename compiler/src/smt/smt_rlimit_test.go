package smt

import "testing"

// pigeonhole(n): n+1 pigeons in n holes, unsat but costly; a fixed instance has a fixed resource cost.
const rlimitHardQuery = `(declare-fun p (Int Int) Bool)
(assert (forall ((i Int)) (=> (and (<= 0 i) (<= i 7)) (or (p i 0) (p i 1) (p i 2) (p i 3) (p i 4) (p i 5) (p i 6)))))
(assert (forall ((i Int) (j Int) (h Int)) (=> (and (<= 0 i) (< i j) (<= j 7) (<= 0 h) (<= h 6)) (not (and (p i h) (p j h))))))`

// ResourceLimit is the deterministic budget: the same query under the same budget gets the same
// verdict every time, and a budget too small to decide it yields Unknown, never a wrong verdict.
func TestSolverResourceLimitIsDeterministicBudget(t *testing.T) {
	z3Available(t)
	tiny, err := Open(Options{ResourceLimit: 1000})
	if err != nil {
		t.Fatalf("open solver: %v", err)
	}
	defer tiny.Close()
	for i := 0; i < 3; i++ {
		if got, _ := tiny.Check(rlimitHardQuery); got != Unknown {
			t.Fatalf("run %d: a 1000-unit budget cannot decide pigeonhole; want unknown, got %s", i, got)
		}
	}
	// Budgets are per query, not cumulative: a cheap query after exhausted ones is still decided.
	if got, _ := tiny.Check("(declare-const x Int)\n(assert (> x 0))\n(assert (not (>= x 0)))"); got != Unsat {
		t.Fatalf("a trivial query must still be decided under the per-query budget, got %s", got)
	}
	ample, err := Open(Options{ResourceLimit: 6_000_000})
	if err != nil {
		t.Fatalf("open solver: %v", err)
	}
	defer ample.Close()
	if got, _ := ample.Check("(declare-const x Int)\n(declare-const y Int)\n(assert (> x 1))\n(assert (> y 1))\n(assert (not (> (* x y) x)))"); got != Unsat {
		t.Fatalf("expected unsat under the production budget, got %s", got)
	}
}

// CheckBudget runs one query under its own budget and restores the session budget afterwards:
// pigeonhole is Unknown at 1000 units but decided by the ample session limit right after.
func TestSolverCheckBudgetIsScopedToOneQuery(t *testing.T) {
	z3Available(t)
	ample, err := Open(Options{ResourceLimit: 6_000_000})
	if err != nil {
		t.Fatalf("open solver: %v", err)
	}
	defer ample.Close()
	budgeted, ok := ample.(interface {
		CheckBudget(string, int64) Result
	})
	if !ok {
		t.Fatal("process solver must offer CheckBudget")
	}
	if got := budgeted.CheckBudget(rlimitHardQuery, 1000); got != Unknown {
		t.Fatalf("a 1000-unit budget cannot decide pigeonhole; want unknown, got %s", got)
	}
	if got := budgeted.CheckBudget("(declare-const x Int)\n(assert (> x 0))\n(assert (< x 0))", 20000); got != Unsat {
		t.Fatalf("a trivial contradiction must be decided under a small budget, got %s", got)
	}
	if got, _ := ample.Check(rlimitHardQuery); got != Unsat {
		t.Fatalf("the session budget must be restored after CheckBudget; got %s", got)
	}
}

func TestAlternateRelevancyIsScopedToIndependentQuery(t *testing.T) {
	z3Available(t)
	for _, independent := range []bool{false, true} {
		solver, err := Open(Options{Independent: independent, ResourceLimit: 6000000})
		if err != nil {
			t.Fatal(err)
		}
		alternate := solver.(interface {
			CheckAlternateRelevancy(string, []string, int64) (Result, map[string]string, bool)
		})
		result, model, supported := alternate.CheckAlternateRelevancy("(declare-const x Int)\n(assert (= x 42))\n", []string{"x"}, 20000)
		if supported != independent {
			t.Fatalf("independent=%v supported=%v", independent, supported)
		}
		if independent && (result != Sat || model["x"] != "42") {
			t.Fatalf("alternate result=%s model=%v", result, model)
		}
		if independent {
			result, _, supported := alternate.CheckAlternateRelevancy(rlimitHardQuery, nil, 1000)
			if !supported || result != Unknown {
				t.Fatalf("resource-limited alternate result=%s supported=%v", result, supported)
			}
		}
		if result, _ := solver.Check("(declare-const x Int)\n(assert (> x 0))\n(assert (< x 0))"); result != Unsat {
			t.Fatalf("next query: %s", result)
		}
		solver.Close()
	}
}

// A check that continues a replayed session has its own budget, larger than the one the
// history ran with. When it exhausts that budget, the answer counts as repeatable.
func TestCheckAfterHistoryHasItsOwnBudget(t *testing.T) {
	z3Available(t)
	const session, raised = 20_000, 200_000
	solver, err := Open(Options{Independent: true, ResourceLimit: session})
	if err != nil {
		t.Fatalf("open solver: %v", err)
	}
	defer solver.Close()
	proc := solver.(*procSolver)
	const cubes = "(declare-const a Int)\n(declare-const b Int)\n(declare-const c Int)\n" +
		"(assert (and (> a 2) (> b 2) (> c 2) (= (+ (* a a a) (* b b b)) (* c c c))))"
	const decided = "(declare-const x Int)\n(assert (> x 3))"
	// The second history has exhausted its own budget, which is repeatable too.
	for round, history := range [][]string{{decided}, {decided, cubes, decided}} {
		if got, _ := proc.CheckAfterHistory(history, cubes, nil, raised); got != Unknown {
			t.Fatalf("the sum of two cubes is decided within %d units: %s", raised, got)
		}
		if used, ok := proc.resourceCount(); !ok || used < raised {
			t.Errorf("round %d: the check stopped after %d units, before its budget of %d", round, used, raised)
		}
		if got := proc.SnapshotUnknownEpoch(); got != uint64(round+1) {
			t.Errorf("round %d: an exhausted budget does not count as repeatable (%d)", round, got)
		}
		if _, transient := proc.UnknownCacheEpoch(); transient != 0 {
			t.Errorf("round %d: %d answers count as transient, want none", round, transient)
		}
	}
}
