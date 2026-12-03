//go:build cgo

package backend

// Link the native pass groups here, beside package llvm, which calls them. As a
// dependency of package llvm or of another native package, an edit to a pass group
// would rerun that cgo package's C and C++ compiles even when the native interface
// has stayed the same; this package compiles only Go.
import (
	_ "elisacore/src/backend/llvmnative/digitcounts"
	_ "elisacore/src/backend/llvmnative/divisionloops"
	_ "elisacore/src/backend/llvmnative/looptransforms"
	_ "elisacore/src/backend/llvmnative/storagepasses"
)
