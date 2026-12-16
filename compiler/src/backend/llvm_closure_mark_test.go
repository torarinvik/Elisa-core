//go:build cgo

package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The program returns the number of its first failing check.
const runWasmMain = `
const module = new WebAssembly.Module(require("fs").readFileSync(process.argv[1]));
try { console.log(new WebAssembly.Instance(module).exports.main()); } catch (error) { console.log(String(error)); }
`

// On WebAssembly a plain function's value is its index in the function table, odd or even.
// A closure mark in the lowest bit made every other function a closure. The second heap lies
// above 2 GiB, where a closure's address has its highest bit set.
func TestWasmFunctionValuesAtOddAndEvenIndices(t *testing.T) {
	tools := map[string]string{}
	for _, tool := range []string{"clang", "wasm-ld", "node"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s unavailable", tool)
		}
		tools[tool] = path
	}
	source, err := os.ReadFile(filepath.Join("testdata", "wasm_function_values.elisa"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	run := func(tool string, arguments ...string) string {
		t.Helper()
		output, err := exec.Command(tools[tool], arguments...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", tool, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	hosts := map[string]string{}
	for _, heap := range []string{"0x100000u", "0x80010000u"} {
		hosts[heap] = filepath.Join(dir, "host-"+heap+".o")
		run("clang", "--target=wasm32", "-O1", "-ffreestanding", "-fno-builtin", "-nostdlib", "-DHEAP_START="+heap,
			"-c", "-o", hosts[heap], filepath.Join("testdata", "wasm_function_values.c"))
	}
	for _, build := range []struct {
		name  string
		level OptimizationLevel
	}{{"O0", OptimizationLevel0}, {"O2", OptimizationLevel2}} {
		result := parseAndAnalyzeBackendTest(t, "wasm_function_values.elisa", string(source))
		object := filepath.Join(dir, build.name+".o")
		options := LLVMObjectEmitOptions{OptLevel: build.level, TargetTriple: "wasm32-unknown-unknown", Serial: true}
		if err := WriteLLVMObjectFileWithOptions(result, object, options); err != nil {
			t.Fatal(err)
		}
		for heap, host := range hosts {
			t.Run(build.name+"/"+heap, func(t *testing.T) {
				module := filepath.Join(t.TempDir(), "program.wasm")
				run("wasm-ld", "--no-entry", "--fatal-warnings", "--export=main", "--initial-memory=2281701376",
					"--max-memory=4294967296", "-o", module, host, object)
				if result := run("node", "-e", runWasmMain, module); result != "0" {
					t.Errorf("main returned %s, want 0", result)
				}
			})
		}
	}
}
