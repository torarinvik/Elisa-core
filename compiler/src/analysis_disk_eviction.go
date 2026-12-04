package main

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Complete analysis snapshots are hundreds of megabytes each, and every new
// analysis key (a compiler change, another source file or option set) adds one.
// After each publish the analysis directory is trimmed back under a byte budget
// by deleting the least recently used *.state files. Recency is the file's
// modification time: publishing sets it, and every successful cache hit
// refreshes it (markAnalysisDiskArtifactUsed).
//
// Only *.state files are candidates. In-progress *.building checkpoints,
// baseline sources, markers and temporary publish files are never deleted
// here, and neither is the snapshot that was just written. Eviction races
// safely with other processes: publishing renames a complete file into
// place, a reader that loses the race to a delete sees a missing file (a
// cache miss), and a reader that already opened or mapped the file keeps its
// inode until it closes it.

// analysisDiskCacheBudgetEnv overrides the byte budget. buildCacheEnvIgnored
// lists it, so changing the budget never changes any cache key.
const analysisDiskCacheBudgetEnv = "ELISACORE_ANALYSIS_CACHE_MAX_BYTES"

const analysisDiskCacheDefaultBudgetBytes int64 = 40 << 30

const analysisDiskCompleteStateSuffix = ".state"

// analysisDiskCacheBudgetBytes returns the configured budget. A missing,
// malformed or nonpositive value selects the default.
func analysisDiskCacheBudgetBytes() int64 {
	configured, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(analysisDiskCacheBudgetEnv)), 10, 64)
	if err != nil || configured <= 0 {
		return analysisDiskCacheDefaultBudgetBytes
	}
	return configured
}

// markAnalysisDiskArtifactUsed records a cache hit by refreshing the file's
// modification time. A failure (for example, another process evicted the
// file meanwhile) only loses recency information, so it is ignored.
func markAnalysisDiskArtifactUsed(path string) {
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

type analysisDiskCacheEntry struct {
	path         string
	sizeBytes    int64
	lastUsedTime time.Time
}

// evictAnalysisDiskCache deletes least recently used complete snapshots in
// directory until the total size of all complete snapshots is within
// budgetBytes. The file at protectedPath is never deleted, even if it alone
// exceeds the budget. Every error is best effort: eviction never fails a build.
func evictAnalysisDiskCache(directory string, protectedPath string, budgetBytes int64) {
	directoryEntries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	candidates := []analysisDiskCacheEntry{}
	totalBytes := int64(0)
	for _, directoryEntry := range directoryEntries {
		name := directoryEntry.Name()
		if !strings.HasSuffix(name, analysisDiskCompleteStateSuffix) || strings.HasPrefix(name, ".") {
			continue
		}
		information, err := directoryEntry.Info()
		if err != nil || !information.Mode().IsRegular() {
			continue // Removed by another process since ReadDir, or not a snapshot.
		}
		path := filepath.Join(directory, name)
		totalBytes += information.Size()
		if path != protectedPath {
			candidates = append(candidates, analysisDiskCacheEntry{path: path, sizeBytes: information.Size(), lastUsedTime: information.ModTime()})
		}
	}
	sort.Slice(candidates, func(left, right int) bool {
		return candidates[left].lastUsedTime.Before(candidates[right].lastUsedTime)
	})
	for _, candidate := range candidates {
		if totalBytes <= budgetBytes {
			return
		}
		// A file another process already deleted still frees its bytes.
		if err := os.Remove(candidate.path); err == nil || os.IsNotExist(err) {
			totalBytes -= candidate.sizeBytes
		}
	}
}
