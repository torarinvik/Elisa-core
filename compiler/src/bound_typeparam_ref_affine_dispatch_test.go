package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A by-reference receiver reaching a by-value `self` through a bound type parameter is
// loaded through the reference. Loading an affine receiver would duplicate a value that
// must not be copied, so the specialization keeps rejecting that call.
func TestRunCLIBoundTypeParamRefToValueSelfRejectsAffineReceiver(t *testing.T) {
	t.Parallel()
	fixturePath := filepath.Join(t.TempDir(), "bound_typeparam_ref_affine_dispatch.elisa")
	src := `protocol Reader:
    def val(self: Self) -> u64

affine struct Box:
    n: u64

impl Reader for Box:
    def val(self: Self) -> u64:
        return self.n

def get[R: Reader](r: mutable R&) -> u64:
    return r.val()

@test
def bound_typeparam_ref_affine_dispatch_test() -> void:
    can Abort.Panic:
        b: mutable Box = Box{n: 7}
        if get(&b) != 7:
            panic("unreachable")
`
	if err := os.WriteFile(fixturePath, []byte(src), 0o644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := runCLI([]string{"-emit", "test", fixturePath}, &stdout, &stderr); exitCode == 0 {
		t.Fatalf("expected the affine by-ref receiver to be rejected, stdout:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), `argument 1 to "Reader.val" expects Box, got mutable Box&`) {
		t.Fatalf("expected the receiver mismatch diagnostic, stderr:\n%s", stderr.String())
	}
}
