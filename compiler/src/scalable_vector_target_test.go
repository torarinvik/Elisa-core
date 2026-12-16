package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"elisacore/src/backend"
)

// On a processor with scalable vectors the vectorizer writes stores whose size is only known as a
// multiple of vscale. LLVM aborts the process when such a size is read as a number, so loops that
// fill a stack buffer must still compile at every optimization level.
func TestRunCLIStackFillsOnScalableVectorTarget(t *testing.T) {
	t.Setenv(backend.TargetCPUEnv, "neoverse-v1")
	src := `@inline(never)
def copied(source: view[u64], count: usize) -> u64 can[Abort.Panic]:
    buffer: mutable u64[4096] = []
    limit: usize = count if count < 4096 else 4096
    for index in 0..<limit |buffer|:
        buffer[index] <- source[index] * 3
    for index in 0..<limit |total: mutable u64 = 0| -> total:
        total <- total ^ buffer[index]

def main() -> i64:
    can Memory.Allocate, Abort.Panic:
        values: darray[u64] = [index.u64() for index in 0..<900]
        return copied(values[0:900], 900).i64() % 100
`
	dir := t.TempDir()
	path := filepath.Join(dir, "stack_fills.elisa")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	for _, level := range []string{"-O1", "-O2", "-O3"} {
		var stdout, stderr bytes.Buffer
		arguments := []string{level, "-target-triple=aarch64-unknown-linux-gnu", "-mcpu=neoverse-v1", "-emit", "obj", "-o", filepath.Join(dir, "stack_fills.o"), path}
		if code := runCLI(arguments, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit %d\n%s", level, code, stderr.String())
		}
	}
}
