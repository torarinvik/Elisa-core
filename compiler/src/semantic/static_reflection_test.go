package semantic

import "testing"

func TestReflectionNamesRespectVisibleFunctions(t *testing.T) {
	analyzeFunctionAnalysisTestSource(t, "reflection_names.elisa", `module Counts:
    private:
        def variants(options: i64, count: i64, limit: i64) -> i64:
            options + count + limit

        def fields(value: i64) -> i64:
            value + 1

    public:
        def measure(value: i64) -> i64:
            variants(value, 2, fields(value))

struct Pair:
    left: i32
    right: i32

def main() -> i32:
    static assert fields(Pair).count == 2
    0 if Counts::measure(2) == 7 else 1
`)
}
