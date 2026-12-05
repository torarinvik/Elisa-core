package backend

import (
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The backend must build with CGO_ENABLED=0, where only the LLVM-unavailable
// stub is compiled. Every non-test file that imports the cgo LLVM bindings
// therefore needs a build constraint that is false without cgo.
func TestLLVMBindingFilesRequireCgo(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		importsBindings := false
		for _, spec := range file.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			importsBindings = importsBindings || importPath == "elisacore/src/backend/llvm" || importPath == "C"
		}
		if importsBindings && !buildConstraintNeedsCgo(t, path) {
			t.Errorf("%s imports the LLVM bindings but builds without cgo; add //go:build cgo", path)
		}
	}
}

// buildConstraintNeedsCgo reports whether the file's //go:build line is false
// whenever cgo is off, on every platform.
func buildConstraintNeedsCgo(t *testing.T, path string) bool {
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(source), "\n") {
		if !constraint.IsGoBuild(line) {
			continue
		}
		expression, err := constraint.Parse(line)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return !expression.Eval(func(tag string) bool { return tag != "cgo" })
	}
	return false
}
