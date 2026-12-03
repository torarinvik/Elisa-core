package compilereuse

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// reuseModule is a three-package program built through the compilereuse command.
type reuseModule struct {
	t         *testing.T
	directory string
	tool      string
	cache     string
	log       string
}

const reuseLibrarySource = `package lib

//go:noinline
func Greeting() string {
	return "hello"
}
`

func newReuseModule(t *testing.T) reuseModule {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a program with the Go command")
	}
	root := t.TempDir()
	module := reuseModule{
		t: t, directory: filepath.Join(root, "module"), tool: filepath.Join(root, "compilereuse"),
		cache: filepath.Join(root, "cache"), log: filepath.Join(root, "decisions.log"),
	}
	build := exec.Command("go", "build", "-o", module.tool, "elisacore/cmd/compilereuse")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the compilereuse command: %v\n%s", err, output)
	}
	module.write("go.mod", "module reusetest\n\ngo 1.25\n")
	module.write("lib/lib.go", reuseLibrarySource)
	module.write("user/user.go", "package user\n\nimport \"reusetest/lib\"\n\nfunc Message() string {\n\treturn lib.Greeting() + \"!\"\n}\n")
	module.write("main.go", "package main\n\nimport (\n\t\"fmt\"\n\n\t\"reusetest/user\"\n)\n\nfunc main() {\n\tfmt.Println(user.Message())\n}\n")
	return module
}

func (module reuseModule) write(name string, contents string) {
	module.t.Helper()
	path := filepath.Join(module.directory, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		module.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		module.t.Fatal(err)
	}
}

// build builds and runs the program, and returns its output and the decisions logged.
func (module reuseModule) build(verify bool) (output string, decisions []string) {
	module.t.Helper()
	if err := os.Remove(module.log); err != nil && !os.IsNotExist(err) {
		module.t.Fatal(err)
	}
	program := filepath.Join(module.directory, "program")
	command := exec.Command("go", "build", "-toolexec="+module.tool, "-o", program, ".")
	command.Dir = module.directory
	command.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off", "ELISA_COMPILE_REUSE_DIR="+module.cache,
		"ELISA_COMPILE_REUSE_LOG="+module.log, "ELISA_COMPILE_REUSE_VERIFY="+map[bool]string{true: "1"}[verify])
	if combined, err := command.CombinedOutput(); err != nil {
		module.t.Fatalf("go build: %v\n%s", err, combined)
	}
	ran, err := exec.Command(program).Output()
	if err != nil {
		module.t.Fatal(err)
	}
	logged, err := os.ReadFile(module.log)
	if err != nil && !os.IsNotExist(err) {
		module.t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(logged)), "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 {
			decisions = append(decisions, fields[0]+" "+fields[1])
		}
	}
	return strings.TrimSpace(string(ran)), decisions
}

func requireDecision(t *testing.T, decisions []string, want string) {
	t.Helper()
	for _, decision := range decisions {
		if decision == want {
			return
		}
	}
	t.Fatalf("decisions %q do not include %q", decisions, want)
}

func TestAnInPlaceBodyEditReusesTheImportersArchive(t *testing.T) {
	module := newReuseModule(t)
	if output, decisions := module.build(false); output != "hello!" {
		t.Fatalf("first build printed %q (decisions %q)", output, decisions)
	}

	module.write("lib/lib.go", strings.Replace(reuseLibrarySource, "hello", "hallo", 1))
	output, decisions := module.build(true)
	if output != "hallo!" {
		t.Fatalf("edited build printed %q", output)
	}
	requireDecision(t, decisions, "compiled reusetest/lib")
	requireDecision(t, decisions, "verified reusetest/user")

	module.write("lib/lib.go", strings.Replace(reuseLibrarySource, "hello", "hullo", 1))
	output, decisions = module.build(false)
	if output != "hullo!" {
		t.Fatalf("second edited build printed %q", output)
	}
	requireDecision(t, decisions, "reused reusetest/user")
}

func TestAnEditThatMovesDeclarationsRecompilesTheImporter(t *testing.T) {
	module := newReuseModule(t)
	module.build(false)
	module.write("lib/lib.go", strings.Replace(reuseLibrarySource, "//go:noinline", "// Greeting greets.\n//go:noinline", 1))
	output, decisions := module.build(true)
	if output != "hello!" {
		t.Fatalf("edited build printed %q", output)
	}
	requireDecision(t, decisions, "compiled reusetest/user")
}
