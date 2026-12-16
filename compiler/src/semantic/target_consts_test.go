package semantic

import (
	"strings"
	"testing"
)

func TestTargetOSConstsDriveStaticIf(t *testing.T) {
	src := `
static if ELISA_TARGET_OS_MACOS:
    const SELECTED: int = 1
static elif ELISA_TARGET_OS_LINUX:
    const SELECTED: int = 2
static else:
    const SELECTED: int = 3
`
	macos := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_macos.elisa", src, AnalyzeOptions{TargetTriple: "arm64-apple-macosx15.4"})
	if value, ok := macos.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 1 {
		t.Fatalf("expected macOS target static if to select 1, got %#v ok=%v", value, ok)
	}
	linux := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_linux.elisa", src, AnalyzeOptions{TargetTriple: "x86_64-unknown-linux-gnu"})
	if value, ok := linux.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 2 {
		t.Fatalf("expected Linux target static if to select 2, got %#v ok=%v", value, ok)
	}
	windows := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_windows.elisa", src, AnalyzeOptions{TargetTriple: "x86_64-pc-windows-msvc"})
	if value, ok := windows.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 3 {
		t.Fatalf("expected Windows target static if to select 3, got %#v ok=%v", value, ok)
	}
}

func TestTargetOSConstsAreVisibleToStaticAssertions(t *testing.T) {
	result := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_assert.elisa", `
static assert ELISA_TARGET_OS_POSIX, "posix target expected"
`, AnalyzeOptions{TargetTriple: "x86_64-unknown-linux-gnu"})
	if errors := strings.Join(result.Errors(), "\n"); errors != "" {
		t.Fatalf("expected target static assert to pass, got:\n%s", errors)
	}
}

func TestTargetNamespaceConstsDriveStaticIf(t *testing.T) {
	src := `
static if target.os == "windows":
    const SELECTED: int = 1
static elif target.arch == "arm64":
    const SELECTED: int = 2
static elif target.features.posix:
    const SELECTED: int = 3
static else:
    const SELECTED: int = 4
`
	result := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_namespace.elisa", src, AnalyzeOptions{TargetTriple: "x86_64-unknown-linux-gnu"})
	if value, ok := result.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 3 {
		t.Fatalf("expected target namespace static if to select 3, got %#v ok=%v", value, ok)
	}
	if value, ok := result.ConstValues["target.os"]; !ok || value.Kind != ConstString || value.String != "linux" {
		t.Fatalf("expected target.os const to be linux, got %#v ok=%v", value, ok)
	}
	if value, ok := result.ConstValues["target.libc.gnu_strerror_r"]; !ok || value.Kind != ConstBool || !value.Bool {
		t.Fatalf("expected target.libc.gnu_strerror_r const to be true, got %#v ok=%v", value, ok)
	}
}

func TestTargetDebugConstsDriveStaticIf(t *testing.T) {
	src := `
static if target.debug:
    const SELECTED: int = 1
static elif DEBUG:
    const SELECTED: int = 2
static else:
    const SELECTED: int = 3
`
	debug := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_debug.elisa", src, AnalyzeOptions{TargetDebug: true})
	if value, ok := debug.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 1 {
		t.Fatalf("expected debug target static if to select 1, got %#v ok=%v", value, ok)
	}
	release := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_release.elisa", src, AnalyzeOptions{TargetDebug: false})
	if value, ok := release.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 3 {
		t.Fatalf("expected release target static if to select 3, got %#v ok=%v", value, ok)
	}
	if value, ok := release.ConstValues["target.release"]; !ok || value.Kind != ConstBool || !value.Bool {
		t.Fatalf("expected target.release const to be true in release mode, got %#v ok=%v", value, ok)
	}
}

func TestTargetCompatibilityAliasesDriveStaticIf(t *testing.T) {
	src := `
static if PLATFORM_WINDOWS:
    const SELECTED: int = 1
static elif PLATFORM_APPLE and ARCH_ARM64:
    const SELECTED: int = 2
static elif PLATFORM_LINUX and ARCH_X86_64:
    const SELECTED: int = 3
static else:
    const SELECTED: int = 4
`
	linux := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_alias_linux.elisa", src, AnalyzeOptions{TargetTriple: "x86_64-unknown-linux-gnu"})
	if value, ok := linux.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 3 {
		t.Fatalf("expected Linux/x86_64 target alias static if to select 3, got %#v ok=%v", value, ok)
	}
	macos := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_alias_macos.elisa", src, AnalyzeOptions{TargetTriple: "arm64-apple-macosx15.4"})
	if value, ok := macos.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 2 {
		t.Fatalf("expected macOS/arm64 target alias static if to select 2, got %#v ok=%v", value, ok)
	}
	windows := analyzeFunctionAnalysisTestSourceWithOptions(t, "target_alias_windows.elisa", src, AnalyzeOptions{TargetTriple: "x86_64-pc-windows-msvc"})
	if value, ok := windows.ConstValues["SELECTED"]; !ok || value.Kind != ConstInt || value.Int != 1 {
		t.Fatalf("expected Windows target alias static if to select 1, got %#v ok=%v", value, ok)
	}
}

func TestTargetByteOrderGuard(t *testing.T) {
	const source = `static if ELISA_TARGET_BIG_ENDIAN:
    static error("requires little endian")
static else:
    static assert ELISA_TARGET_LITTLE_ENDIAN
`
	for _, target := range []string{"aarch64-unknown-linux", "powerpc64le-linux", "mipsel-linux", "sparcel-linux", "x86_64-apple-darwin"} {
		analyzeFunctionAnalysisTestSourceWithOptions(t, "guard.elisa", source, AnalyzeOptions{TargetTriple: target})
	}
	for _, target := range []string{"aarch64_be-linux", "powerpc64-linux", "mips-linux", "sparc-linux", "s390x-linux"} {
		result := analyzePermissionGrantTestSourceAllowingErrorsWithOptions(t, "guard.elisa", source, AnalyzeOptions{TargetTriple: target})
		if all := strings.Join(result.Errors(), "\n"); !strings.Contains(all, "static error: requires little endian") {
			t.Errorf("%s: %s", target, all)
		}
	}
}
