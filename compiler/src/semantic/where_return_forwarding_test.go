//go:build cgo

package semantic

import "testing"

func TestWhereReturnForwardsDirectCallContract(t *testing.T) {
	src := `
def bounded(x: i32) -> i32 where result >= 1 and result <= 8:
    assert x >= 1 and x <= 8
    return x
def forward(x: i32) -> i32 where result >= 1 and result <= 8:
    return bounded(x)
`
	if errs := analyzeContractStrict(t, "where_return_forwarding.elisa", src).Errors(); len(errs) != 0 {
		t.Fatalf("an identical direct-call where return contract should forward modularly, got: %v", errs)
	}
}

const dependentProducer = `
def choose(limit: i64, x: i64) -> i64 where result >= 0 and result < limit:
    assert x >= 0 and x < limit
    return x
`

func TestWhereDependentForwarding(t *testing.T) {
	for name, body := range map[string]string{
		"transitive": `def use(n: i64, m: i64 where m <= n, x: i64) -> i64 where result < n:
    return choose(m, x)`,
		"subset": `def use(n: i64, x: i64) -> i64 where result < n:
    return choose(n, x)`,
		"reordered": `def use(n: i64, x: i64) -> i64 where n > result and 0 <= result:
    return choose(x: x, limit: n)`,
		"weaker": `def use(n: i64, x: i64) -> i64 where result <= n:
    return choose(n, x)`,
		"argument": `def consume(n: i64, index: i64 where index < n) -> i64:
    return index
def use(n: i64, x: i64) -> i64:
    return consume(n, choose(n, x))`,
		"local": `def use(n: i64, x: i64) -> i64:
    index: i64 where index < n = choose(n, x)
    return index`,
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeContractStrict(t, name+".elisa", dependentProducer+body+"\n")
			if errs := result.Errors(); len(errs) != 0 {
				t.Fatalf("valid forwarding rejected: %v", errs)
			}
			if countRefinementProof(result, "where", ProofProvenContract) == 0 {
				t.Fatalf("no modular proof: %v", result.ProofReport)
			}
		})
	}
}

func TestWhereDependentCounterexamples(t *testing.T) {
	for name, body := range map[string]string{
		"wrong_bound": `def use(n: i64, m: i64, x: i64) -> i64 where result < n:
    return choose(m, x)`,
		"wrong_named_bound": `def use(n: i64, m: i64) -> i64 where result >= 0 and result < n:
    return choose(x: n, limit: m)`,
		"stronger": `def use(n: i64, x: i64) -> i64 where result > 0:
    return choose(n, x)`,
		"wrong_local": `def use(n: i64, m: i64, x: i64) -> i64:
    index: i64 where index < n = choose(m, x)
    return index`,
		"unconstrained_local": `def use(n: i64, x: i64) -> i64:
    index: i64 where index < n = x
    return index`,
		"wrong_argument": `def consume(n: i64, index: i64 where index < n) -> i64:
    return index
def use(n: i64, m: i64, x: i64) -> i64:
    return consume(n, choose(m, x))`,
	} {
		t.Run(name, func(t *testing.T) {
			result := analyzeContractStrict(t, name+".elisa", dependentProducer+body+"\n")
			if len(result.Errors()) == 0 || countRefinementProof(result, "where", ProofProvenContract) != 0 {
				t.Fatalf("unsound forwarding: %v", result.ProofReport)
			}
		})
	}
}
