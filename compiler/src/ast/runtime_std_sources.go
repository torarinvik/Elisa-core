package ast

import (
	"os"
	"path/filepath"
)

// IsRuntimeStdSource reports whether path is a standard-library source file.
func IsRuntimeStdSource(path string) bool {
	// Real builds carry the full include path, so the parent directory identifies the whole
	// stdlib (every file, not a hand-maintained subset).
	if filepath.Base(filepath.Dir(path)) == "elisacore_std" {
		return true
	}
	// Fallback for contexts that carry an unqualified file name (test harnesses that load
	// the stdlib by bare name). Lists every elisacore_std source.
	return runtimeStdBaseNames[filepath.Base(path)]
}

// RejectsStdInternals reports whether source at path may not use the mechanisms the
// standard library keeps to itself: the Arena type and `in OWNER:` over a region. User code
// places memory with regions. ELISACORE_STD_INTERNALS=1 lifts the restriction for the
// compilers' own sources and for tests of the mechanisms themselves.
func RejectsStdInternals(path string) bool {
	return os.Getenv("ELISACORE_STD_INTERNALS") != "1" && !IsRuntimeStdSource(path)
}

// runtimeStdBaseNames identifies stdlib source files by bare name. Keep in sync
// with runtime/elisacore_std/*.elisa (the directory check above covers full-path builds).
var runtimeStdBaseNames = map[string]bool{
	"allocator.elisa": true, "arena.elisa": true,
	"arena_alloc_realloc.elisa": true, "arena_collection_stacks.elisa": true,
	"arena_defaults_and_pointers.elisa": true, "arena_format.elisa": true,
	"arena_lifecycle.elisa": true, "arena_region_blocks.elisa": true, "arena_region_cache.elisa": true,
	"collections.elisa": true, "debug_referee.elisa": true,
	"collections_inline_vec_flags.elisa": true, "collections_array_algorithms.elisa": true,
	"collections_hashing.elisa": true, "collections_dict.elisa": true,
	"collections_set.elisa": true, "collections_index_map.elisa": true,
	"deque.elisa": true, "elisacore_runtime.elisa": true, "elisacore_runtime_concurrency.elisa": true,
	"elisacore_concurrency_threads.elisa": true, "elisacore_concurrency_pool.elisa": true,
	"elisacore_concurrency_tasks.elisa": true, "elisacore_concurrency_await.elisa": true,
	"elisacore_runtime_prelude.elisa": true, "elisacore_runtime_strings.elisa": true,
	"elisacore_runtime_string_views.elisa": true, "elisacore_parse_float.elisa": true,
	"elisacore_parse_float_algorithms.elisa": true, "elisacore_regex.elisa": true,
	"elisacore_regex_automaton.elisa": true, "elisacore_regex_search.elisa": true,
	"elisacore_json.elisa": true, "elisacore_json_lex.elisa": true,
	"elisacore_json_parse.elisa": true, "elisacore_json_values.elisa": true, "elisacore_json_handles.elisa": true,
	"elisacore_runtime_system_bridge.elisa": true, "heap.elisa": true, "names.elisa": true,
	"native_runtime_support.elisa": true, "runtime.elisa": true, "stores.elisa": true,
	"stores_core.elisa": true, "stores_packed_dense.elisa": true, "stores_packed_encoding.elisa": true,
	"stores_packed_sparse.elisa": true, "stores_rows.elisa": true, "stores_types.elisa": true,
	"test.elisa": true,
}
