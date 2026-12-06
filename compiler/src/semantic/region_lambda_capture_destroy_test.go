//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

// A closure that captures a view after its region was destroyed copies a dangling view.

func lambdaCaptureSource(body string) string {
	return `def invoke(callback: fn() -> i64) -> i64:
    return callback()

def main() -> i64 can[Abort.Panic, Memory.Allocate, Memory.Release]:
    region scratch(64):
        bytes: mutable darray[u8] @scratch = [65.u8(), 0.u8()]
        borrowed: sview @scratch = bytes.as_sview()
` + body
}

func TestLambdaCaptureAfterDestroyRejected(t *testing.T) {
	source := lambdaCaptureSource(`        destroy scratch
        return invoke(fn() => borrowed[0].i64())
`)
	result := analyzeFunctionAnalysisTestSourceWithSemanticErrors(t, "lambda_capture_after_destroy.elisa", source)
	joined := strings.Join(result.Errors(), "\n")
	if !strings.Contains(joined, `value "borrowed" cannot be used: region dependency facts were invalidated by destroy of region "scratch"`) {
		t.Fatalf("want the capture after destroy rejected, got: %s", joined)
	}
}

func TestLambdaCaptureBeforeDestroyAccepted(t *testing.T) {
	source := lambdaCaptureSource(`        result: i64 = invoke(fn() => borrowed[0].i64())
        destroy scratch
        return result
`)
	result := analyzeFunctionAnalysisTestSource(t, "lambda_capture_before_destroy.elisa", source)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("must be allowed, got: %s", strings.Join(errs, "\n"))
	}
}
