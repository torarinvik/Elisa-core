package semantic

import (
	"strings"
	"testing"
)

func TestFreshIdentitySpecialization(t *testing.T) {
	const source = `struct Pool[Owner]:
    value: i32

struct Handle[Owner]:
    index: i32

def create[Owner](value: i32) -> Pool[Owner]:
    Pool[Owner]{value: value}

def issue[Owner](pool: Pool[Owner]) -> Handle[Owner]:
    Handle[Owner]{index: pool.value}

def read[Owner](pool: Pool[Owner], handle: Handle[Owner]) -> i32:
    pool.value + handle.index

def main() -> i32:
    left = create[fresh](20)
    right = create[fresh](1)
    token = issue(left)
    0 if read(left, token) == 40 and read(right, issue(right)) == 2 else 1
`
	analyzeFunctionAnalysisTestSource(t, "pool.elisa", source)
	crossed := strings.Replace(source, "read(left, token)", "read(right, token)", 1)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "pool.elisa", crossed)
	diagnostics := strings.Join(result.Errors(), "\n")
	if !strings.Contains(diagnostics, `argument 2 to "read" expects Handle[$fresh@`) || !strings.Contains(diagnostics, "got Handle[$fresh@") {
		t.Fatalf("expected different handle identities: %v", result.Errors())
	}

	joined := strings.Replace(source, "token = issue(left)", "token = left.issue() if left.value > 1 else issue(left)", 1)
	uniform := strings.Replace(joined, "read(left, token)", "left.read(handle: token)", 1)
	analyzeFunctionAnalysisTestSource(t, "joined.elisa", uniform)
	for _, tc := range []struct{ before, after, want string }{
		{"left.read", "right.read", `argument 2 to "read" expects Handle[$fresh@`},
		{"else issue(left)", "else issue(right)", "ternary branches are incompatible: Handle[$fresh@"},
	} {
		body := strings.Replace(uniform, tc.before, tc.after, 1)
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "crossed.elisa", body)
		if !strings.Contains(strings.Join(result.Errors(), "\n"), tc.want) {
			t.Fatalf("missing owner conflict for %s: %v", tc.after, result.Errors())
		}
	}

	factory := strings.ReplaceAll(source, "create[fresh](", "factory(")
	factory = strings.Replace(factory, "    left =", "    factory = create[fresh]\n    left =", 1)
	analyzeFunctionAnalysisTestSource(t, "factory.elisa", factory)
	mixed := strings.Replace(factory, "read(left, token)", "read(right, token)", 1)
	bad := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "factory_mixed.elisa", mixed)
	if !strings.Contains(strings.Join(bad.Errors(), "\n"), "expects Handle[$fresh@") {
		t.Fatalf("factory calls shared an identity: %v", bad.Errors())
	}

	// Ordinary named arguments keep their usual nominal identity.
	analyzeFunctionAnalysisTestSource(t, "shared.elisa", "struct fresh:\n    tag: i32\n"+crossed)
	// Distinct occurrences on one line must remain distinct as well.
	sameLine := strings.Replace(source, "read(left, token)", "read(create[fresh](20), issue(create[fresh](20)))", 1)
	result = analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "same_line.elisa", sameLine)
	diagnostics = strings.Join(result.Errors(), "\n")
	if !strings.Contains(diagnostics, `argument 1 to "issue" expects Pool[$fresh@`) || !strings.Contains(diagnostics, "got Pool[$fresh@") {
		t.Fatalf("same-line identities collapsed: %v", result.Errors())
	}
}

func TestFreshIdentityComprehension(t *testing.T) {
	const source = `struct Pool[Owner]:
    value: i32

def create[Owner](value: i32) -> Pool[Owner]:
    Pool[Owner]{value: value}

def project[Owner](pool: Pool[Owner]) -> i32:
    pool.value

def main() -> i32 can[Memory.Allocate, Abort.Panic]:
    factory = create[fresh]
    outer = factory(1)
    values = [BODY for i in 0..<2]
    0
`
	once := strings.Replace(source, "BODY for i in 0..<2", "pool for pool in [factory(1)]", 1)
	analyzeFunctionAnalysisTestSource(t, "once.elisa", once)
	for _, body := range []string{"outer", "project(factory(1))", "project(create[fresh](1))"} {
		analyzeFunctionAnalysisTestSource(t, "shared.elisa", strings.Replace(source, "BODY", body, 1))
	}
	for _, body := range []string{"create[fresh](1)", "factory(1)", "(factory(1), i)", "[factory(1)]"} {
		result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "collected.elisa", strings.Replace(source, "BODY", body, 1))
		if !strings.Contains(strings.Join(result.Errors(), "\n"), "iteration-local fresh identity") {
			t.Fatalf("%s: %v", body, result.Errors())
		}
	}
}
