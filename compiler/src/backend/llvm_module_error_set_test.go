//go:build cgo

package backend

import "testing"

// An error set declared in a module is spelled bare inside that module, both as a
// whole family and as a list of its tags, in a local's declared type.
func TestModuleErrorSetSpelledBareInLocalType(t *testing.T) {
	for _, localType := range []string{"error[Problem]", "error[Problem.First, Problem.Second]"} {
		t.Run(localType, func(t *testing.T) {
			result := parseAndAnalyzeBackendTest(t, "module_error_set_local.elisa", `module Things:
    error Problem:
        First
        Second

    public:
        def make(flag: bool) -> i64 error[Problem]:
            raise Problem.First if flag
            return 1

        def use(flag: bool) -> i64:
            value: i64 `+localType+` = make(flag)
            catch value:
                good:
                    return good
                Problem.First:
                    return 0
                Problem.Second:
                    return 2

def main() -> i64:
    return Things::use(false)
`)
			if _, err := generateLLVMIRWithDefaultPackedLoweringForTest(result); err != nil {
				t.Fatalf("module error set in a local type: %v", err)
			}
		})
	}
}
