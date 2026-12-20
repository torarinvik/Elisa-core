package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestStandardLibraryIncludeResolvesBothSpellings checks that `std:NAME` and `@std/NAME`
// name the same file in the compiler's standard library directory, as Stage1 resolves them.
func TestStandardLibraryIncludeResolvesBothSpellings(t *testing.T) {
	directory := compilerStandardLibraryDirectory()
	if directory == "" {
		t.Fatal("compiler standard library directory not found")
	}
	want := filepath.Join(directory, "elisacore_json.elisa")
	for _, spelling := range []string{"std:elisacore_json.elisa", "@std/elisacore_json.elisa"} {
		got, err := resolveExpandedIncludePath(t.TempDir(), spelling, nil)
		if err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		if got != want {
			t.Fatalf("%s resolved to %s, want %s", spelling, got, want)
		}
	}
	if _, err := resolveExpandedIncludePath(t.TempDir(), "std:no_such_file.elisa", nil); err == nil {
		t.Fatal("a missing standard library file must not resolve")
	}
}

// TestStandardLibraryIncludeExpandsInSource checks that an included std: file is spliced in.
func TestStandardLibraryIncludeExpandsInSource(t *testing.T) {
	entry := filepath.Join(t.TempDir(), "main.elisa")
	if err := os.WriteFile(entry, []byte("include \"std:test.elisa\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source, err := readSourceWithIncludes(entry, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "include \"std:") {
		t.Fatal("std: include was left unexpanded")
	}
}

func TestStandardLibraryPageDigests(t *testing.T) {
	var program strings.Builder
	program.WriteString(`include "std:sha256.elisa"

def matches(message: view[u8], expected: u8[32]) -> bool can[Abort.Panic]:
    assert message.len.u64() <= 0x1fffffffffffffff
    actual = Sha256::digest(message)
    all index, byte in actual[0:32].enumerate() where byte == expected[index]

def main() -> i64 can[Abort.Panic]:
    input: u8[129] =
        for index in 0..<129 |bytes: mutable u8[129] = []| -> bytes:
            bytes[index] <- index.u8()
`)
	var input [129]byte
	for i := range input {
		input[i] = byte(i)
	}
	for _, length := range []int{0, 1, 55, 56, 63, 64, 65, 119, 120, 127, 128, 129} {
		digest := sha256.Sum256(input[:length])
		expected := strings.ReplaceAll(fmt.Sprint(digest), " ", ", ")
		fmt.Fprintf(&program, "    return %d if not matches(input[0:%d], %s)\n", length+1, length, expected)
	}
	program.WriteString("    0\n")
	expectRunsAtO0AndO2(t, program.String())
}

func TestStandardLibraryExclusivePublication(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("requires POSIX file descriptors")
	}
	// Both optimization levels run against the same directory.
	expectRunsAtO0AndO2(t, fmt.Sprintf(`include "std:posix_file.elisa"

def main() -> i64 can[Blocking.IO, Memory.Allocate, Memory.Release, Abort.Panic, Unsafe.PointerCast]:
    destination: cstr = %q
    name: mutable darray[u8] = PosixFile::temporary_name(destination)
    stream: mutable heap void& = get PosixFile::create_temporary(name[:]) else return 1
    defer block:
        _ = fclose(stream)
        _ = unlink(&name[0])
    return 2 if not PosixFile::lock_exclusive(stream)
    return 3 if not PosixFile::synchronize(stream)
    return 4 if not PosixFile::link_exclusive((&name[0]).cast[cstr], destination)
    return 5 if PosixFile::link_exclusive((&name[0]).cast[cstr], destination)
    return 6 if not PosixFile::synchronize_parent(destination)
    unlink(destination.cast[u8&]).i64()
`, filepath.Join(t.TempDir(), "published")))
}

// TestStandardLibrarySynchronizeReachesStableStorage checks that PosixFile's synchronization
// asks Darwin for F_FULLFSYNC (51): its fsync leaves the data in the drive's cache, where a power
// failure can still lose it. Other POSIX targets have only fsync.
func TestStandardLibrarySynchronizeReachesStableStorage(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("requires POSIX file descriptors")
	}
	path := filepath.Join(t.TempDir(), "synchronize.elisa")
	source := `include "std:posix_file.elisa"

def kept(stream: void&) -> bool can[Blocking.IO]:
    PosixFile::synchronize(stream)

def named(path: cstr) -> bool can[Blocking.IO, Memory.Allocate, Abort.Panic, Unsafe.PointerCast]:
    PosixFile::synchronize_parent(path)
`
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if exitCode := runCLI([]string{"-emit", "llvm", path}, &stdout, &stderr); exitCode != 0 {
		t.Fatalf("expected the program to compile, stderr:\n%s", stderr.String())
	}
	output := stdout.String()
	full := strings.Contains(output, "@fcntl(i32 %") && strings.Contains(output, "i32 51")
	if runtime.GOOS == "darwin" && !full {
		t.Fatalf("expected Darwin synchronization to call fcntl with F_FULLFSYNC, got:\n%s", output)
	}
	if runtime.GOOS != "darwin" && strings.Contains(output, "@fcntl(") {
		t.Fatalf("expected synchronization off Darwin to use fsync alone, got:\n%s", output)
	}
	if !strings.Contains(output, "@fsync(") {
		t.Fatalf("expected synchronization to fall back to fsync, got:\n%s", output)
	}
}

func TestStandardLibraryDirectoryEntries(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
		t.Skip("requires directory streams")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "module.so"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	expectRunsAtO0AndO2(t, fmt.Sprintf(`include "std:elisacore_directories.elisa"

def main() -> i64 can[Blocking.IO, Memory.Allocate, Memory.Release, Unsafe.PointerCast, Abort.Panic]:
    catch Directories::open(%q):
        directory:
            valid: bool =
                name: sview = get Directories::next(directory) else ""
                name == "module.so"
            done: bool = Directories::next(directory) == null
            0 if Directories::close(directory) and valid and done else 1
        error _: 2
`, dir))
}
