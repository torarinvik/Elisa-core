//go:build cgo

package backend

import "elisacore/src/backend/llvm"

// A private, zero-initialized auto arena that never reaches an allocator
// has no storage or hint to release. Examine the complete IR so even an
// allocation or an escape on a single control-flow path preserves cleanup.
func (g *llvmGenerator) elideUnusedAutoArenas() {
	if len(g.emptyArenaCandidates) == 0 {
		return
	}
	candidates := g.emptyArenaCandidates
	g.emptyArenaCandidates = nil
	free := llvm.GetNamedFunction(g.module, cStringFree("arena_free"))
	for _, arena := range candidates {
		var cleanup []llvm.ValueRef
		forwarded := false
		empty := true
		for use := llvm.GetFirstUse(arena); use != nil; use = llvm.GetNextUse(use) {
			user := llvm.GetUser(use)
			if llvm.IsStore(user) && llvm.GetOperand(user, 1) == arena && !llvm.IsVolatile(user) && llvm.IsNonAtomic(user) && llvm.IsNull(llvm.GetOperand(user, 0)) {
				continue
			}
			if free != nil && llvm.IsCall(user) && llvm.CalledValue(user) == free && llvm.NumCallArgs(user) == 1 && llvm.GetOperand(user, 0) == arena {
				cleanup = append(cleanup, user)
				continue
			}
			if !g.forwardsUnusedArgument(user, arena, map[llvm.ValueRef]bool{}) {
				empty = false
				break
			}
			forwarded = true
		}
		if !empty {
			continue
		}
		for _, call := range cleanup {
			llvm.EraseInstruction(call)
		}
		// Preserve calls and their pointer operands. Inlining or dead argument
		// elimination removes the stack slot once forwarding disappears.
		if !forwarded {
			for use := llvm.GetFirstUse(arena); use != nil; use = llvm.GetFirstUse(arena) {
				llvm.EraseInstruction(llvm.GetUser(use))
			}
			llvm.EraseInstruction(arena)
		}
	}
}

// A region argument used only as a lifetime witness can cross several
// calls. Require a known definition for every hop and inspect every use.
// A recursive edge, indirect call, write, capture or load keeps cleanup.
func (g *llvmGenerator) forwardsUnusedArgument(call, value llvm.ValueRef, unused map[llvm.ValueRef]bool) bool {
	if !llvm.IsCall(call) {
		return false
	}
	fn := llvm.CalledValue(call)
	if fn == nil || g.functions[llvm.ValueName(fn)] != fn || llvm.CountBasicBlocks(fn) == 0 || llvm.CountParams(fn) != llvm.NumCallArgs(call) {
		return false
	}
	if linkage := llvm.GetLinkage(fn); linkage != llvm.InternalLinkage && linkage != llvm.PrivateLinkage {
		return false
	}
	matched := false
	for i := llvm.Unsigned(0); i < llvm.NumCallArgs(call); i++ {
		if llvm.GetOperand(call, i) != value {
			continue
		}
		matched = true
		param := llvm.GetParam(fn, i)
		if proven, seen := unused[param]; seen {
			if !proven {
				return false
			}
			continue
		}
		unused[param] = false
		for use := llvm.GetFirstUse(param); use != nil; use = llvm.GetNextUse(use) {
			if !g.forwardsUnusedArgument(llvm.GetUser(use), param, unused) {
				return false
			}
		}
		unused[param] = true
	}
	return matched
}
