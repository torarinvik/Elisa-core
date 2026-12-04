package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAnalysisDiskEvictionFile(t *testing.T, path string, sizeBytes int, lastUsedTime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, sizeBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, lastUsedTime, lastUsedTime); err != nil {
		t.Fatal(err)
	}
}

func analysisDiskEvictionFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestAnalysisDiskEvictionRemovesLeastRecentlyUsedStates(t *testing.T) {
	directory := t.TempDir()
	base := time.Now().Add(-time.Hour)
	oldest := filepath.Join(directory, "a.state")
	middle := filepath.Join(directory, "b.state")
	newest := filepath.Join(directory, "c.state")
	checkpoint := filepath.Join(directory, "d.building")
	writeAnalysisDiskEvictionFile(t, oldest, 100, base)
	writeAnalysisDiskEvictionFile(t, middle, 100, base.Add(time.Minute))
	writeAnalysisDiskEvictionFile(t, newest, 100, base.Add(2*time.Minute))
	writeAnalysisDiskEvictionFile(t, checkpoint, 1000, base.Add(-time.Hour))

	// A cache hit on the oldest file makes it the most recently used.
	markAnalysisDiskArtifactUsed(oldest)
	evictAnalysisDiskCache(directory, newest, 200)

	if analysisDiskEvictionFileExists(middle) {
		t.Fatal("least recently used state survived eviction")
	}
	for _, kept := range []string{oldest, newest, checkpoint} {
		if !analysisDiskEvictionFileExists(kept) {
			t.Fatalf("%s was evicted", filepath.Base(kept))
		}
	}
}

func TestAnalysisDiskEvictionNeverRemovesTheProtectedState(t *testing.T) {
	directory := t.TempDir()
	protected := filepath.Join(directory, "big.state")
	other := filepath.Join(directory, "other.state")
	writeAnalysisDiskEvictionFile(t, protected, 500, time.Now().Add(-2*time.Hour))
	writeAnalysisDiskEvictionFile(t, other, 10, time.Now())
	evictAnalysisDiskCache(directory, protected, 100)
	if !analysisDiskEvictionFileExists(protected) || analysisDiskEvictionFileExists(other) {
		t.Fatal("eviction must keep the protected state and remove the rest")
	}
}

func TestAnalysisDiskEvictionToleratesMissingFilesAndDirectories(t *testing.T) {
	evictAnalysisDiskCache(filepath.Join(t.TempDir(), "missing"), "", 0)
	markAnalysisDiskArtifactUsed(filepath.Join(t.TempDir(), "missing.state"))
	artifact := analysisDiskArtifact{key: "k", path: filepath.Join(t.TempDir(), "k.state")}
	if _, err := artifact.read(); !os.IsNotExist(err) {
		t.Fatalf("evicted artifact read error = %v, want not-exist (a cache miss)", err)
	}
}

func TestAnalysisDiskEvictionRunsAfterPublish(t *testing.T) {
	t.Setenv(analysisDiskCacheBudgetEnv, "150")
	directory := t.TempDir()
	stale := filepath.Join(directory, "stale.state")
	writeAnalysisDiskEvictionFile(t, stale, 100, time.Now().Add(-time.Hour))
	artifact := analysisDiskArtifact{key: "fresh", path: filepath.Join(directory, "fresh.state")}
	if err := artifact.publish(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if analysisDiskEvictionFileExists(stale) || !analysisDiskEvictionFileExists(artifact.path) {
		t.Fatal("publish did not evict the stale state while keeping the new one")
	}
	if _, err := artifact.read(); err != nil {
		t.Fatal(err)
	}
}

func TestAnalysisDiskCacheBudgetVariableDoesNotChangeCacheKeys(t *testing.T) {
	t.Setenv(analysisDiskCacheBudgetEnv, "123")
	if analysisDiskCacheBudgetBytes() != 123 {
		t.Fatal("budget override not applied")
	}
	for _, entry := range compilerCacheEnvKey() {
		if strings.HasPrefix(entry, analysisDiskCacheBudgetEnv+"=") {
			t.Fatal("budget variable leaks into the cache key environment")
		}
	}
	t.Setenv(analysisDiskCacheBudgetEnv, "garbage")
	if analysisDiskCacheBudgetBytes() != analysisDiskCacheDefaultBudgetBytes {
		t.Fatal("malformed budget must fall back to the default")
	}
}
