package semantic_test

import "os"

// These tests exercise the mechanisms the standard library keeps to itself.
func init() {
	_ = os.Setenv("ELISACORE_STD_INTERNALS", "1")
}
