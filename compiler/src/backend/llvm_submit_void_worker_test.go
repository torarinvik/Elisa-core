//go:build cgo

package backend

import (
	"strings"
	"testing"
)

// A worker that returns nothing runs through pool_submit1_void, whose task keeps a zero
// u8, so pool_submit1 is never instantiated with a void result.
func TestVoidWorkerSubmitUsesTheVoidRuntimeEntry(t *testing.T) {
	result := parseAndAnalyzeBackendTest(t, "backend_void_worker.elisa", parallelForConcurrencyPrelude+`
def pool_submit1_void[A](pool: ThreadPool&, fn: fn(A) -> void, arg: A) -> Task[u8, Pending] can[Pool.Submit, Memory.Allocate, Abort.Panic]:
	task: Task[u8, Pending] = zeroed
	return move task

def note(index: usize) -> void:
	pass

def run_nursery() -> void:
	can Pool.Create, Pool.Shutdown, Pool.WaitAll, Pool.Submit:
		nursery workers(2):
			for worker in 0..<2.usize():
				submit note(worker)
`)
	output, err := GenerateLLVMIRWithOpt(result, OptimizationLevel0)
	if err != nil {
		t.Fatalf("GenerateLLVMIRWithOpt returned error: %v", err)
	}
	body := functionBodyForDeferTest(t, output, "run_nursery")
	if !strings.Contains(body, `@"pool_submit1_void$`) {
		t.Fatalf("expected the void worker to be submitted through pool_submit1_void, got:\n%s", body)
	}
	if strings.Contains(body, `@"pool_submit1$`) {
		t.Fatalf("pool_submit1 must not be instantiated for a void worker, got:\n%s", body)
	}
}
