package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The noalias stamp is on by default and `-fmay-alias` is the stable, non-env way to
// withdraw it; `-fnoalias` restores it after an earlier `-fmay-alias`. The flags change a
// process-global env var at parse time, so each subtest restores it to avoid leaking the
// choice into other tests.
func TestNoaliasStampsByDefaultAndMayAliasWithdrawsIt(t *testing.T) {
	const envKey = "ELISACORE_MAY_ALIAS"
	repoRoot := repoRootFromMainTest(t)
	path := filepath.Join(repoRoot, "compiler", "noalias_cli_probe.elisa")

	emit := func(t *testing.T, extra ...string) string {
		prev, had := os.LookupEnv(envKey)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(envKey, prev)
			} else {
				_ = os.Unsetenv(envKey)
			}
		})
		args := append([]string{"-emit", "llvm", "-O0"}, extra...)
		args = append(args, path)
		var stdout, stderr bytes.Buffer
		if code := runCLI(args, &stdout, &stderr); code != 0 {
			t.Fatalf("emit llvm failed (%d):\n%s", code, stderr.String())
		}
		return stdout.String()
	}

	defineHasNoalias := func(ir string) bool {
		for _, line := range strings.Split(ir, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "define ") && strings.Contains(trimmed, "noalias") {
				return true
			}
		}
		return false
	}

	t.Run("default stamps noalias", func(t *testing.T) {
		if !defineHasNoalias(emit(t)) {
			t.Fatal("expected noalias on the scalar mutable-ref param by default")
		}
	})

	t.Run("may-alias withdraws it", func(t *testing.T) {
		if defineHasNoalias(emit(t, "-fmay-alias")) {
			t.Fatal("expected NO noalias under -fmay-alias")
		}
	})

	t.Run("noalias after may-alias restores it", func(t *testing.T) {
		if !defineHasNoalias(emit(t, "-fmay-alias", "-fnoalias")) {
			t.Fatal("expected -fnoalias to restore the stamp after -fmay-alias")
		}
	})
}
