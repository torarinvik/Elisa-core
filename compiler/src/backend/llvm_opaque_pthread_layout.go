//go:build cgo

package backend

import (
	"fmt"
	"strings"

	"elisacore/src/backend/llvm"
	"elisacore/src/semantic"
)

func pthreadOpaqueLayout(t *semantic.OpaqueType) (size, alignment int) {
	if t.CHeader != "pthread.h" {
		return 0, 0
	}
	switch t.CType {
	case "pthread_mutex_t":
		return llvm.PthreadMutexSize, llvm.PthreadMutexAlign
	case "pthread_cond_t":
		return llvm.PthreadCondSize, llvm.PthreadCondAlign
	case "pthread_once_t":
		return llvm.PthreadOnceSize, llvm.PthreadOnceAlign
	default:
		return 0, 0
	}
}

func (g *llvmGenerator) lowerOpaqueType(t *semantic.OpaqueType) (llvm.TypeRef, error) {
	size, alignment := pthreadOpaqueLayout(t)
	if size == 0 {
		return llvm.PointerTypeInContext(g.context, 0), nil
	}
	if requested := strings.TrimSpace(g.requestedTargetTriple); requested != "" {
		host := llvm.GetDefaultTargetTriple()
		native := llvm.GoString(host) == requested
		llvm.DisposeMessage(host)
		if !native {
			return nil, fmt.Errorf("inline %s requires the host pthread layout", t.CType)
		}
	}
	if err := g.ensureTargetMachine(); err != nil {
		return nil, err
	}
	// The word array preserves the C alignment when embedded in another type.
	word := llvm.IntTypeInContext(g.context, llvm.UnsignedInt(8*alignment))
	storage := llvm.ArrayType2(word, llvm.Uint64(size/alignment))
	if int(llvm.ABISizeOfType(g.targetData, storage)) != size ||
		int(llvm.ABIAlignmentOfType(g.targetData, storage)) != alignment {
		return nil, fmt.Errorf("cannot represent inline %s with its host size and alignment", t.CType)
	}
	return storage, nil
}
