//go:build cgo

package backend

import (
	"os/exec"
	"path/filepath"
	"testing"
)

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

func TestErrorOrdinalCast(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "error_ordinal.elisa", `error Reason:
    First
    Second
    Third

def decline_library() -> i64 error[Reason]:
    raise Reason.Third

def run() -> i64:
    catch decline_library():
        value: 99
        error reason: reason.i64()

def main() -> i32:
    return 1 if Reason.First.i64() != 0
    return 2 if Reason.Second.u32() != 1
    0 if run() == 2 else 3
`)
	dir := t.TempDir()
	object := filepath.Join(dir, "ordinal.o")
	if err := WriteLLVMObjectFileWithOptions(result, object, LLVMObjectEmitOptions{Serial: true}); err != nil {
		t.Fatal(err)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang required to execute error ordinal test")
	}
	program := filepath.Join(dir, "ordinal")
	if out, err := exec.Command(clang, linkArguments(object, "-o", program)...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v %s", err, out)
	}
	if err := exec.Command(program).Run(); err != nil {
		t.Fatalf("wrong direct or caught error ordinal: %v", err)
	}
}

// Two errors are equal when they are the same variant, whatever a payload holds, also
// in a set where some variant carries one.
func TestErrorWithPayloadComparesByVariant(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "error_payload_equality.elisa", `error Problem:
    Database(code: i32)
    Capacity
    Broken

def failed(code: i32) -> i64 error[Problem]:
    raise Problem.Capacity if code == 0
    raise Problem.Broken if code == 1
    raise Problem.Database(code)

def classify(code: i32) -> i32:
    catch failed(code):
        value: 0
        error failure:
            return 1 if failure == Problem.Capacity
            return 2 if failure != Problem.Broken
            3

def same(left: i32, right: i32) -> bool:
    catch failed(left):
        value: false
        error first:
            catch failed(right):
                other: false
                error second: first == second

def main() -> i32:
    return 1 if classify(0) != 1 or classify(1) != 3 or classify(7) != 2
    return 2 if not same(7, 8) or not same(0, 0)
    return 3 if same(0, 7) or same(1, 0)
    0
`)
	dir := t.TempDir()
	object := filepath.Join(dir, "equality.o")
	if err := WriteLLVMObjectFileWithOptions(result, object, LLVMObjectEmitOptions{Serial: true}); err != nil {
		t.Fatal(err)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang required to execute error equality test")
	}
	program := filepath.Join(dir, "equality")
	if out, err := exec.Command(clang, linkArguments(object, "-o", program)...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v %s", err, out)
	}
	if err := exec.Command(program).Run(); err != nil {
		t.Fatalf("errors with a payload compared wrongly: %v", err)
	}
}
