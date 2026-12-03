package compilereuse

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// goCommandCompile is a compile command line in the form the Go command writes.
func goCommandCompile(extra ...string) []string {
	arguments := []string{
		"-o", "/work/b042/_pkg_.a", "-trimpath", "/work/b042=>", "-p", "example/lib", "-lang=go1.25",
		"-complete", "-buildid", "action/action", "-goversion", "go1.27.4", "-c=4", "-nolocalimports",
		"-importcfg", "/work/b042/importcfg", "-pack",
	}
	return append(append(arguments, extra...), "./lib.go", "/work/b042/_cgo_gotypes.go")
}

func TestParseCompileInvocationReadsTheGoCommandLine(t *testing.T) {
	invocation, err := parseCompileInvocation(goCommandCompile())
	if err != nil {
		t.Fatal(err)
	}
	if invocation.packagePath != "example/lib" || invocation.outputPath != "/work/b042/_pkg_.a" ||
		invocation.buildID != "action/action" || invocation.importConfigPath != "/work/b042/importcfg" {
		t.Fatalf("unexpected invocation %+v", invocation)
	}
	if want := []string{"./lib.go", "/work/b042/_cgo_gotypes.go"}; !reflect.DeepEqual(invocation.sourceFiles, want) {
		t.Fatalf("source files %v, want %v", invocation.sourceFiles, want)
	}
	for _, flag := range invocation.flags {
		if flag.name == "c" {
			t.Fatalf("the worker count entered the key: %+v", flag)
		}
	}
	for path, want := range map[string]string{"/work/b042/_cgo_gotypes.go": "$WORK/_cgo_gotypes.go", "/work/b042=>": "$WORK=>"} {
		if got := invocation.normalizeWorkDirectory(path); got != want {
			t.Fatalf("normalized %q to %q, want %q", path, got, want)
		}
	}
}

func TestParseCompileInvocationRefusesWhatTheKeyDoesNotCover(t *testing.T) {
	for name, arguments := range map[string][]string{
		"unknown flag":          goCommandCompile("-newflag"),
		"second output":         goCommandCompile("-asmhdr", "/work/b042/go_asm.h"),
		"optimization printout": goCommandCompile("-m"),
		"standard library":      goCommandCompile("-std"),
		"non-Go argument":       append(goCommandCompile(), "lib.s"),
		"missing value":         {"-o"},
		"no build ID":           {"-o", "out.a", "-p", "example/lib", "-importcfg", "cfg", "lib.go"},
	} {
		if _, err := parseCompileInvocation(arguments); !errors.Is(err, errNotReusable) {
			t.Errorf("%s: got %v, want errNotReusable", name, err)
		}
	}
}

func TestParseResponseFileMatchesTheCompilersRules(t *testing.T) {
	contents := []byte("-o \"/work/b 1/_pkg_.a\"\n-p 'example/lib'\n\"a\\\"b\\$c\"\n\"\"\nplain\\ word\nsplit\\\nline trailing\\")
	want := []string{"-o", "/work/b 1/_pkg_.a", "-p", "example/lib", "a\"b$c", "", "plain word", "splitline", "trailing"}
	if got := parseResponseFile(contents); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExpandResponseFilesReplacesAtArguments(t *testing.T) {
	responseFile := filepath.Join(t.TempDir(), "arguments")
	if err := os.WriteFile(responseFile, []byte("-p example/lib\n./lib.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := expandResponseFiles([]string{"-o", "out.a", "@" + responseFile})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-o", "out.a", "-p", "example/lib", "./lib.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
