//go:build cgo

package semantic

import (
	"strings"
	"testing"
)

func TestThreadedDictionaryRemoval(t *testing.T) {
	for _, receiver := range []string{"left", "right"} {
		result := analyzeContractStrict(t, "threaded_dictionary.elisa", `
def arena_dict_remove[K, T](m: mutable dict[K, T]&, key: K) -> bool:
    return false

struct Storage:
    left: mutable dict[u64, i64]
    right: mutable dict[u64, i64]

def erase(storage: lmut Storage, key: u64) -> void:
    storage.left <- storage.`+receiver+`.remove(key) can Global{Read,Write}
`)
		errs := result.Errors()
		if receiver == "left" && len(errs) != 0 {
			t.Fatalf("matching receiver: %v", errs)
		}
		if receiver == "right" && (len(errs) == 0 || !strings.Contains(errs[0], "cannot assign bool")) {
			t.Fatalf("different receiver: %v", errs)
		}
	}
}

func TestThreadedSetRemoval(t *testing.T) {
	result := analyzeContractStrict(t, "threaded_set.elisa", `
def arena_set_remove[T](s: mutable set[T]&, key: T) -> bool:
    return false

def erase(values: lmut set[u64], key: u64) -> void:
    values <- values.remove(key)
`)
	if errs := result.Errors(); len(errs) != 0 {
		t.Fatalf("matching set receiver: %v", errs)
	}
}
