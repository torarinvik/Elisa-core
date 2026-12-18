//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

func TestGuardConditionListRequiresBoolOnEveryLine(t *testing.T) {
	for _, value := range []string{"count\n        true", "true\n        count", "count"} {
		src := "def probe(count: i64) -> i64:\n    return 1 if:\n        " + value + "\n    return 2\n"
		result := analyzeTreeTestSourceWithSemanticErrors(t, "guard.elisa", src)
		if len(result.Errors()) == 0 {
			t.Fatalf("non-bool guard accepted: %s", value)
		}
		joined := strings.Join(result.Errors(), "\n")
		if !strings.Contains(joined, "bool") {
			t.Fatalf("missing bool type diagnostic: %s", joined)
		}
	}
	analyzeTreeTestSource(t, "guard.elisa", "def probe(a: bool, b: bool) -> i64:\n    return 1 if:\n        a\n        b\n    return 2\n")
}

func TestGroupedGuardViewLengthWithElementRead(t *testing.T) {
	const source = `def read(bytes: view[u8]) -> bool:
    requires bytes.len >= 25
    true

def checked(bytes: view[u8]) -> bool:
    return false if:
        bytes.len < 25
        bytes[0] > 2
    read(bytes)
`
	for _, valid := range []string{source, strings.Replace(source, "bytes.len < 25", "25 > bytes.len", 1)} {
		if errors := analyzeContractStrict(t, "guard.elisa", valid).Errors(); len(errors) != 0 {
			t.Fatalf("valid length guard rejected: %v", errors)
		}
	}
	weak := strings.Replace(source, "bytes.len < 25", "bytes.len < 24", 1)
	errors := analyzeContractStrict(t, "guard.elisa", weak).Errors()
	if len(errors) != 1 || !strings.Contains(errors[0], `precondition of "read"`) {
		t.Fatalf("insufficient length guard should fail: %v", errors)
	}
}
