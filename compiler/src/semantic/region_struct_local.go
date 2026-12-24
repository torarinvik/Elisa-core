package semantic

import "elisacore/src/ast"

// Locally-constructed structs that own region-allocated container fields need a region
// identity so a call site can thread that region into a callee's struct-ref region param
// (`def f(b: mutable Bag& @r)`). The region rides the ARGUMENT's RefType wrapper — never the
// StructType (the "a struct's TYPE never carries its fields' regions" invariant, region_containers.go)
// — exactly as a struct PARAM threads its region. This is the locally-constructed analogue of the
// already-supported param-threading path: the field-growth in the callee is allocated into the
// recorded region, and the same interior-taint / region-poly-adopt escape checks that guard the
// param-threaded form cover every borrow-out vector here too (no new lifetime power).

// peelToStructType strips Ref wrappers and returns the underlying StructType.
func peelToStructType(t Type) (*StructType, bool) {
	for {
		if rt, ok := t.(*RefType); ok {
			t = rt.Elem
			continue
		}
		// A generic struct instantiation (`Vector[i64]`) has the generic struct's field shape:
		// substituting type arguments never adds or removes a region-less container field.
		if gi, ok := t.(*GenericInstanceType); ok && gi != nil {
			t = gi.Base
			continue
		}
		st, ok := t.(*StructType)
		return st, ok
	}
}

// structHasRegionlessContainerField reports whether a struct has at least one region-less
// container/view field — the fields that an ambient region would back at construction and that
// a callee could grow through a struct-ref region param.
func structHasRegionlessContainerField(st *StructType) bool {
	return structHasRegionlessContainerFieldSeen(st, map[*StructType]bool{})
}

// ownsRegionlessContainer reports a struct type with a region-less container field.
func ownsRegionlessContainer(t Type) bool {
	st, ok := peelToStructType(t)
	return ok && structHasRegionlessContainerField(st)
}

// structHasRegionlessContainerFieldSeen also descends through plain nested structs. A local
// outer aggregate owns the backing storage of an inline nested aggregate, so a projected path
// such as `workspace.scratch.values` must be able to thread the outer local's region just like
// the one-level `workspace.values` form. The seen set keeps recursive type graphs fail-closed.
func structHasRegionlessContainerFieldSeen(st *StructType, seen map[*StructType]bool) bool {
	if st == nil {
		return false
	}
	if seen[st] {
		return false
	}
	seen[st] = true
	for _, f := range st.Fields {
		if isRegionlessContainer(f.Type) {
			return true
		}
		if ft, ok := f.Type.(*StructType); ok && structHasRegionlessContainerFieldSeen(ft, seen) {
			return true
		}
	}
	return false
}

// isRegionlessContainer reports a growable container whose type names no region.
func isRegionlessContainer(t Type) bool {
	switch container := t.(type) {
	case *DArrayType:
		return container != nil && container.Region == ""
	case *DictType:
		return container != nil && container.Region == ""
	case *SetType:
		return container != nil && container.Region == ""
	}
	return false
}

// recordStructLocalAllocRegion records the ambient region that backs a freshly-constructed
// struct local's container fields, so call sites can thread it into a callee's region param.
// No-ops unless there is an ambient region, the binding is a container-bearing struct, and the
// initializer genuinely produces a struct whose container fields live in that ambient region.
//
// Two admissible initializer forms, both of which allocate the struct's container fields into the
// caller's ambient region:
//
//	(1) a fresh struct literal — `bag: Bag = Bag([], [])` — the inline-construction case; or
//	(2) a call to a region-POLYMORPHIC function returning container-bearing data —
//	    `bag: Bag = make_bag()`. A region-poly result is allocated in the ambient (threaded)
//	    region even though its type is region-less (the region rides the threaded arena, not the
//	    type), so it lives in EXACTLY the same region a struct-literal local would (see
//	    region_containers.go's region-poly carve-out / exprIsRegionPolyResultCarryingRegionData).
//
// SOUNDNESS: form (2) is gated on exprIsRegionPolyResultCarryingRegionData, which requires the
// callee be RegionPolymorphic AND the result transitively carry region storage. A function that
// returns a struct holding data from some OTHER region (e.g. a region-param it was handed) is NOT
// region-polymorphic on that data, so it fails the gate and is not recorded — the local then falls
// back to the conservative "cannot infer region parameter" rejection rather than being threaded
// with a wrong region. Recording the AMBIENT region for a region-poly result is correct because
// that is the very region the callee allocated into (it threaded the caller's `__region_auto`).
func (a *Analyzer) recordStructLocalAllocRegion(sym *Symbol, bindingType Type, value ast.Expr, valueType Type) {
	if a == nil || sym == nil || value == nil || a.currentStructLocalAllocRegion == nil {
		return
	}
	// An optional struct local (`bag: Bag? = make_bag()`) holds the same container fields
	// inline, so its backing region is recorded exactly like the bare struct's.
	if optional, isOptional := stripRefForBounds(bindingType).(*OptionalType); isOptional && optional != nil {
		bindingType = optional.Value
	}
	st, ok := peelToStructType(bindingType)
	if !ok || !structHasRegionlessContainerField(st) {
		return
	}
	// A by-value copy of an ELEMENT of a region-carrying container (`last: T = xs[i]`) shares that
	// element's field backings, which live in (or, by the container's store-escape checks,
	// outlive) the container's own region. Growth through the copy therefore belongs in that
	// region — the same place `xs[i].f.push(..)` grows — and the copy is usually written back.
	if index, isIndex := unwrapParenForRegionPoly(value).(*ast.IndexExpr); isIndex && index.Index2 == nil {
		if owner := a.containerRegionOf(stripRefForBounds(a.exprType(index.Object))); owner != "" && a.structLocalRegionIsLive(owner) {
			a.currentStructLocalAllocRegion[sym] = owner
			return
		}
	}
	// A region-polymorphic builder call leaves its result in the region threaded to it, which is
	// the caller's when this function hands storage out, also where no region is open here.
	call, _ := unwrapParenForRegionPoly(value).(*ast.CallExpr)
	if a.declaredCallReturnRegions[call] == "" && a.exprIsRegionPolyResultCarryingRegionData(value, valueType) {
		if region := a.regionPolyResultRegion(value); region != "" {
			a.currentStructLocalAllocRegion[sym] = region
		}
		return
	}
	region := a.activeContainerRegionName()
	if region == "" {
		return
	}
	if owner := a.declaredCallReturnRegions[call]; owner != "" && a.structLocalRegionIsLive(owner) {
		a.currentStructLocalAllocRegion[sym] = owner
		return
	}
	// A plain value block introduces a lexical scope, not a new arena.
	// Only follow literal construction, never an arbitrary forwarded binding.
	result := unwrapParenForRegionPoly(value)
	for {
		block, ok := result.(*ast.ExprBlock)
		if !ok || block.Value == nil {
			break
		}
		result = unwrapParenForRegionPoly(block.Value)
	}
	if _, isLit := result.(*ast.StructLitExpr); isLit {
		a.currentStructLocalAllocRegion[sym] = region
		return
	}
	// An update can retain the base backing only when every replacement is
	// scalar or a similarly safe update of that same base's field.
	if update, ok := recordUpdateUnwrapParen(value).(*ast.RecordUpdateExpr); ok && update != nil {
		// Do not infer a whole record's backing from a field or indexed base:
		// such a path can pass through storage owned by a different region.
		if base, ok := recordUpdateUnwrapParen(update.Base).(*ast.Ident); ok && base != nil && a.recordUpdatePreservesBacking(update, 0) {
			if sourceRegion := a.structLocalArgRegion(base); sourceRegion != "" {
				a.currentStructLocalAllocRegion[sym] = sourceRegion
				return
			}
		}
	}
	// A by-value copy preserves the container descriptors and therefore the backing
	// region of a previously recorded local. Carry only that exact source region; the
	// use-site liveness check in attachStructLocalArgRegion still rejects a dead owner,
	// and reassignment of this destination clears the record.
	if sourceRegion := a.structLocalArgRegion(value); sourceRegion != "" {
		a.currentStructLocalAllocRegion[sym] = sourceRegion
		return
	}
}

// invalidateStructLocalAllocRegionOnAssign drops the region recorded for a struct local when it
// is REASSIGNED. The record is pinned at declaration; a reassignment can point the local at a
// struct whose fields live in a different (possibly shorter-lived, now-dead) region, so the
// recorded region becomes stale. Re-recording from the new RHS is NOT sound here: there is no
// use-site region-liveness check, so a reassignment inside a `region inner:` scope followed by a
// use after `inner` dies must NOT thread `inner`. Clearing reverts the local to the conservative
// "cannot infer region parameter" rejection — sound at the cost of re-rejecting the (niche)
// reassign-then-thread pattern, which a future use-site liveness check could re-admit.
func (a *Analyzer) invalidateStructLocalAllocRegionOnAssign(target, value ast.Expr, valueType Type) {
	if a == nil || a.currentStructLocalAllocRegion == nil || a.currentScope == nil {
		return
	}
	ident, ok := target.(*ast.Ident)
	if !ok {
		return
	}
	if sym, ok := a.currentScope.Lookup(ident.Name); ok && sym != nil {
		delete(a.currentStructLocalAllocRegion, sym)
		// Re-admit only a source whose owner is independently known at this exact
		// assignment. Unknown values remain unthreadable; known dead owners still fail
		// the use-site liveness check. This preserves declaration-time invalidation
		// while allowing a safe same-owner or longer-lived local copy.
		a.recordStructLocalAllocRegion(sym, sym.Type, value, valueType)
	}
}

// structLocalArgRegion returns the recorded alloc-region for an argument expression that is a
// bare identifier bound to a struct local whose container fields live in an ambient region.
func (a *Analyzer) structLocalArgRegion(arg ast.Expr) string {
	if a == nil || arg == nil || a.currentStructLocalAllocRegion == nil {
		return ""
	}
	// Accept `bag` and `&bag` / `(&bag)` reborrow forms.
	for {
		switch e := arg.(type) {
		case *ast.CanExpr:
			arg = e.Expr
			continue
		case *ast.ParenExpr:
			arg = e.Inner
			continue
		case *ast.AddrOfExpr:
			arg = e.Operand
			continue
		}
		break
	}
	// A FIELD PATH into the local counts too, not just the bare local: `&buffers.history`
	// names a sub-struct of `buffers`, and the whole of `buffers` -- nested struct fields
	// included -- was constructed into the one ambient region that got recorded. Threading
	// that region for `&buffers.history` therefore rests on exactly the assumption the bare
	// `&buffers` case already rests on, one level deeper; it is not a new class of trust.
	// Without this, growing a container inside a struct-local's field through a callee was
	// simply unexpressible: the callee correctly inferred `__rg_hist`, and the call site then
	// failed with "cannot infer region parameter". The use-site liveness gate in
	// attachStructLocalArgRegion applies unchanged.
	ident := rootIdentExpr(arg)
	if ident == nil || a.currentScope == nil {
		return ""
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok || sym == nil {
		return ""
	}
	return a.currentStructLocalAllocRegion[sym]
}

// structLocalRegionIsLive reports whether a recorded struct-local alloc-region is still LIVE (in
// scope and not destroyed) at the current program point. This is the use-site liveness gate that
// closes the use-after-scope-exit hole: a named `region r(N):` is live only within its block, so
// after the block (the region symbol leaves currentScope) or after `destroy r` (regionState marked
// Destroyed) the recorded region is DEAD and must not be threaded into a callee.
//
// Synthesized regions are always live for the whole function body and never appear in
// currentRegions/currentScope as region owners: the inferred auto-region (`__auto_*`, opened by
// maybeWrapFunctionBodyInAutoRegion for the function body) and the program-lifetime `perm` arena.
// Those remain threadable.
func (a *Analyzer) structLocalRegionIsLive(region string) bool {
	if region == "" {
		return false
	}
	// Function-scoped / program-lifetime synthesized regions: always live.
	if region == "perm" || a.isCompilerGeneratedAutoRegion(region) {
		return true
	}
	// The hidden region a region-polymorphic function was handed outlives the function.
	if region == regionPolymorphicImplicitParamName {
		return a.currentFuncType != nil && a.currentFuncType.RegionPolymorphic
	}
	// Named region: live iff still a region owner in scope and not destroyed. Once the
	// `region r:` block exits, the symbol is no longer in currentScope (lookup fails);
	// `destroy r` sets Destroyed.
	sym, state := a.lookupRegionState(region)
	if sym == nil {
		return false
	}
	return !state.Destroyed
}

// taintGrownArgument notes that a callee taking ARG by the mutable reference PARAM may grow what
// the local behind ARG holds in REGION, as a push written at the call would.
func (a *Analyzer) taintGrownArgument(arg ast.Expr, param *RefType, region string) {
	root := rootIdentExpr(stripAddrAndParens(arg))
	if !param.Mutable || root == nil || a.currentScope == nil {
		return
	}
	if sym, ok := a.currentScope.Lookup(root.Name); ok && sym != nil {
		a.taintNamedStructInterior(sym, region)
	}
}

// attachStructLocalArgRegion stamps the recorded struct-local region onto a region-less struct-ref
// argument type so the call's region-param binding (collectRegionBinding via the RefType arm) can
// thread it into the callee. Returns argType unchanged unless the parameter is a region-param
// struct ref and the argument is a region-bearing struct local. The region lands on the RefType
// wrapper, not the StructType — preserving the struct-type-region invariant.
func (a *Analyzer) attachStructLocalArgRegion(arg ast.Expr, argType, paramType Type, regionParams map[string]bool, callee *FuncType) (ast.Expr, Type) {
	if a == nil || len(regionParams) == 0 {
		return arg, argType
	}
	pr, ok := paramType.(*RefType)
	if ok && pr != nil && pr.Region == "" {
		// A container-ref param (`names: mutable darray[T]& @r`, the region rides the container)
		// receiving a CONTAINER FIELD of a recorded struct local (`last.names`): that field's
		// backing lives in the local's recorded region, exactly as for `&local` to a struct param.
		if pc := containerRegion(pr.Elem); pc != "" && regionParams[pc] {
			place := stripParenExpr(stripAddrAndParens(arg))
			region := ""
			switch p := place.(type) {
			case *ast.FieldExpr:
				region = a.structLocalArgRegion(p)
			case *ast.IndexExpr:
				// `&rows[i]` of a container of containers: the element container's backing
				// grows in the outer container's region, exactly as `rows[i].push(v)` does.
				if p.Index2 == nil {
					region = containerRegion(stripRefForBounds(a.exprType(p.Object)))
				}
			}
			{
				if region != "" && a.structLocalRegionIsLive(region) {
					a.taintGrownArgument(place, pr, region)
					switch at := argType.(type) {
					case *RefType:
						if stamped, applied := stampContainerRegion(at.Elem, region); applied {
							cp := cloneRefType(at)
							cp.Elem = stamped
							return arg, cp
						}
					default:
						if stamped, applied := stampContainerRegion(argType, region); applied {
							return arg, stamped
						}
					}
				}
			}
		}
		return arg, argType
	}
	if !ok || pr == nil || pr.Region == "" || !regionParams[pr.Region] {
		return arg, argType
	}
	if _, ok := peelToStructType(pr.Elem); !ok {
		return arg, argType
	}
	region := a.structLocalArgRegion(arg)
	if region == "" && !pr.Mutable && containsString(callee.InferredRegionParams, pr.Region) {
		region = a.recordParameterBorrowFrame(arg, callee)
	}
	// A nested struct field reached through a region-carrying reference inherits the
	// parent's storage region. Unlike a locally constructed struct, this provenance
	// comes from the reference itself (and therefore remains valid only for that
	// reference's lifetime); fieldObjectExprRegion stops at an intermediate field
	// that already carries its own region.
	if region == "" {
		if address, ok := stripParenExpr(arg).(*ast.AddrOfExpr); ok {
			if projected, ok := stripParenExpr(address.Operand).(*ast.FieldExpr); ok {
				region = a.fieldObjectExprRegion(projected.Object, a.exprType(projected.Object))
			}
		}
	}
	if region == "" {
		return arg, argType
	}
	// USE-SITE LIVENESS GATE: only thread a region that is still live at the call. A recorded
	// named region whose `region r:` scope has already exited (or been `destroy`ed) is DEAD;
	// threading it would bind a dead region to the callee's region param → use-after-free.
	// Falling through (return argType unchanged) makes the binding fail → conservative
	// "cannot infer region parameter" rejection. This only REMOVES threadings, never adds — sound.
	if !a.structLocalRegionIsLive(region) {
		return arg, argType
	}
	a.taintGrownArgument(arg, pr, region)
	// The argument is a struct VALUE (auto-ref'd at the call) or already a region-less struct ref.
	// Produce a `Struct& @region` whose RefType carries the threadable region.
	switch at := argType.(type) {
	case *RefType:
		if at.Region != "" {
			return arg, argType
		}
		cp := cloneRefType(at)
		cp.Region = region
		return arg, cp
	case *StructType:
		// The argument is a struct VALUE. Pass its address, exactly as the ordinary
		// call-argument auto-ref does: the call must carry an explicit address-of so the
		// backend passes a pointer rather than loading the struct by value (a bare field
		// path was otherwise lowered as a by-value load into a pointer parameter), and the
		// address must be as writable as the parameter demands (an immutable binding must
		// not be written through a `mutable T& @r` formal).
		autoref := &ast.AddrOfExpr{Position: arg.Pos(), Operand: arg}
		ref, ok := a.analyzeExpr(autoref).(*RefType)
		if !ok || ref == nil || ref.Region != "" || (pr.Mutable && !ref.Mutable) {
			return arg, argType
		}
		cp := cloneRefType(ref)
		cp.Region = region
		a.exprTypes[autoref] = cp
		return autoref, cp
	}
	return arg, argType
}

// structOwnsRegionlessBuffers reports a by-value struct whose container fields carry no
// region of their own (their storage lives wherever the struct value was built).
func structOwnsRegionlessBuffers(t Type) bool {
	st, ok := StripAggregateStateType(t).(*StructType)
	return ok && structHasRegionlessContainerField(st)
}

// recordStructLocalHomeRegion pins a fresh struct local's buffers to the ambient region at
// its declaration -- the region a container local declared at the same point is stamped with.
func (a *Analyzer) recordStructLocalHomeRegion(sym *Symbol) {
	if a == nil || sym == nil || sym.Kind != SymbolLocal || !structOwnsRegionlessBuffers(sym.Type) {
		return
	}
	sym.HomeRegion = a.activeContainerRegionName()
}

// narrowStructLocalHomeRegionOnWrite: a write through the local (`s = v`, `s.buf = v`) can
// install storage from any region live at the write, and every live region outlives the
// ambient one there. Keep whichever of the old and new ambient regions dies first.
func (a *Analyzer) narrowStructLocalHomeRegionOnWrite(target ast.Expr) {
	if a == nil || a.currentScope == nil {
		return
	}
	ident := rootIdentExpr(target)
	if ident == nil {
		return
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok || sym == nil || sym.HomeRegion == "" {
		return
	}
	current := a.activeContainerRegionName()
	if current != "" && a.regionStoreEscapes(sym.HomeRegion, current) {
		sym.HomeRegion = current
	}
}

// An immutable by-value parameter is live throughout this activation.
// A polymorphic function may use its allocation arena only when the
// callee cannot return the borrow. Keep allocation and borrow results
// separate even when the function returns an owned collection.
func (a *Analyzer) recordParameterBorrowFrame(arg ast.Expr, callee *FuncType) string {
	if a.currentFuncType == nil || a.currentScope == nil || a.currentFuncDecl == nil || a.currentFuncDecl.AmbientGrownContainerRegion != "" {
		return ""
	}
	id, ok := stripAddrAndParens(arg).(*ast.Ident)
	if !ok {
		return ""
	}
	sym, found := a.currentScope.Lookup(id.Name)
	if !found || sym == nil || sym.Kind != SymbolParam || sym.Mutable {
		return ""
	}
	if _, record := sym.Type.(*StructType); !record {
		return ""
	}
	if !a.permitsShortRecordBorrow(callee) {
		return ""
	}
	if a.currentFuncType.RegionPolymorphic {
		return regionPolymorphicImplicitParamName
	}
	frame := a.activeContainerRegionName()
	if !a.isCompilerGeneratedAutoRegion(frame) {
		return ""
	}
	return frame
}

func (a *Analyzer) permitsShortRecordBorrow(callee *FuncType) bool {
	// A short borrow cannot be relayed to another destination, even
	// if the call returns void. Exclude writable paths, opaque callbacks
	// and effects that can publish a reference outside the call.
	if len(callee.PermissionParams) != 0 || len(callee.TypeParams) != 0 {
		return false
	}
	a.noteEffects(callee)
	for _, ref := range functionPermissionRefs(callee) {
		if ref.Name != "Abort" && ref.Name != "Memory" {
			return false
		}
	}
	for _, param := range callee.Params[:funcTypeExplicitParamCount(callee)] {
		// A view of numbers can receive results but cannot store a borrow.
		if scalarViewOutput(param) {
			continue
		}
		if _, callback := param.(*FuncType); callback || a.hasMutableBorrowCapability(param) {
			return false
		}
	}
	result := callee.Return
	if union, ok := result.(*ErrorUnionType); ok {
		if union.Errors.HasPayloads() {
			return false
		}
		result = union.Value
	}
	if callee.ReturnRegion != "" || a.typeCarriesBorrowedStorage(result, map[Type]bool{}) {
		return false
	}
	return true
}

// A read-only record of fixed scalar views has the same escape properties
// as its component views. Element writes cannot retain a reference and
// the callee cannot replace a view descriptor.
func scalarViewOutput(param Type) bool {
	if view, ok := param.(*ViewType); ok {
		return isScalarValueType(view.Elem)
	}
	ref, ok := param.(*RefType)
	if !ok || ref.Mutable || ref.Linear {
		return false
	}
	record, ok := ref.Elem.(*StructType)
	if !ok || record.Dynamic != nil || len(record.Fields) == 0 {
		return false
	}
	for _, field := range record.Fields {
		view, ok := field.Type.(*ViewType)
		if field.Mutable || !ok || !isScalarValueType(view.Elem) {
			return false
		}
	}
	return true
}
