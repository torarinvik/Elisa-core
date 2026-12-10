package semantic

import (
	"strings"
	"testing"
)

func TestAnalyzeRangeQueries(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "range_query.elisa", `def is_square(value: i64) -> bool:
    any root in 0..=value where root * root == value

def all_distinct(values: darray[i64]) -> bool:
    all first in 0..<values.count where (all second in 0..<first where values[first] != values[second])

def counts_down(limit: u32) -> bool:
    all step in limit..>0 where step > 0
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected semantic errors: %v", errs)
	}
}

func TestAnalyzeRangeQueryRequiresBoolCondition(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "range_query_condition.elisa", `def probe(limit: i64) -> bool:
    any index in 0..<limit where index + 1
`)
	if !strings.Contains(strings.Join(result.Errors(), "\n"), "bool") {
		t.Fatalf("expected a bool condition error, got %v", result.Errors())
	}
}
