//go:build cgo

package backend

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// The backend tests exercise the mechanisms the standard library keeps to itself.
	_ = os.Setenv("ELISACORE_STD_INTERNALS", "1")
	if os.Getenv("ELISACORE_TEST_NATIVE_WORKERS") == "1" {
		RunPartitionWorkerIfRequested()
	}
	os.Exit(m.Run())
}
