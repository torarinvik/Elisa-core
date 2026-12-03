//go:build cgo

package backend

import "elisacore/src/backend/llvm"

// A private, zero-initialized auto arena that never reaches an allocator
// has no storage or hint to release. Examine the complete IR so even an
// allocation or an escape on a single control-flow path preserves cleanup.
func (s *functionState) elideUnusedAutoArenas() {
	if len(s.emptyArenaCandidates) == 0 {
		return
	}
	free := llvm.GetNamedFunction(s.g.module, cStringFree("arena_free"))
	for _, arena := range s.emptyArenaCandidates {
		if autoArenaHasOnlyEmptyCleanup(arena, free) {
			for use := llvm.GetFirstUse(arena); use != nil; use = llvm.GetFirstUse(arena) {
				llvm.EraseInstruction(llvm.GetUser(use))
			}
			llvm.EraseInstruction(arena)
		}
	}
}

func autoArenaHasOnlyEmptyCleanup(arena, free llvm.ValueRef) bool {
	for use := llvm.GetFirstUse(arena); use != nil; use = llvm.GetNextUse(use) {
		user := llvm.GetUser(use)
		if llvm.IsStore(user) &&
			llvm.GetOperand(user, 1) == arena &&
			!llvm.IsVolatile(user) &&
			llvm.IsNonAtomic(user) &&
			llvm.IsNull(llvm.GetOperand(user, 0)) {
			continue
		}
		if free != nil && llvm.IsCall(user) &&
			llvm.CalledValue(user) == free &&
			llvm.NumCallArgs(user) == 1 &&
			llvm.GetOperand(user, 0) == arena {
			continue
		}
		return false
	}
	return true
}
