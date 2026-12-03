package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"

	"elisacore/src/backend"
)

// prewarmNativeCacheIdentities hashes the running compiler and the loaded LLVM
// library on their own goroutines and returns a function that waits for both.
// Both digests are memoized, so the cache keys that ask for them later find
// them ready instead of hashing on the build's own thread.
func prewarmNativeCacheIdentities() (join func()) {
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		_, _ = compilerSourceStamp()
	}()
	go func() {
		defer workers.Done()
		_, _ = backend.LLVMLibraryIdentity()
	}()
	return workers.Wait
}

// The same partition layout and disk store are used by standalone invocations
// and retained servers. Only exact current bitcode can authorize partition reuse.
func newPersistentObjectSession() *backend.IncrementalObjectSession {
	session := backend.NewIncrementalObjectSession(backend.NativeObjectPartitions(), 4<<30)
	if analysisDiskCacheEnabled() {
		session.UseDiskIncrementalDefaults()
	}
	if !buildCacheEnabled() || os.Getenv("ELISACORE_PARTITION_CACHE") == "0" {
		return session
	}
	root, err := buildCacheRoot()
	if err != nil {
		return session
	}
	stamp, err := compilerSourceStamp()
	if err != nil {
		return session
	}
	library, err := backend.LLVMLibraryIdentity()
	if err != nil {
		return session
	}
	hash := sha256.New()
	testRunnerCacheWriteString(hash, "partition-compiler-and-llvm-v1")
	testRunnerCacheWriteString(hash, stamp)
	testRunnerCacheWriteString(hash, library)
	session.EnableDiskCache(filepath.Join(root, "partitions"), hex.EncodeToString(hash.Sum(nil)), 2<<30)
	return session
}
