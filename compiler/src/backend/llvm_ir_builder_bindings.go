//go:build cgo

package backend

import "elisacore/src/backend/llvm"

// llvmValueRef is the value handle shared by the backend emitters.
type llvmValueRef = llvm.ValueRef
