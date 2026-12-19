package semantic

import (
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// isUnhandledErrorUnionType reports whether t is an error union carrying at least one
// error variant. Such a value is affine in spirit: it must be consumed (handled or
// propagated), never silently dropped.
func isUnhandledErrorUnionType(t Type) bool {
	eu, ok := t.(*ErrorUnionType)
	return ok && eu != nil && eu.Errors != nil && len(eu.Errors.Tags) > 0
}

func isAffineHandleType(t Type) bool {
	t = StripAggregateStateType(t)
	switch tt := t.(type) {
	case *GenericInstanceType:
		base, ok := tt.Base.(*StructType)
		if !ok {
			return false
		}
		return base.Affine
	case *StructType:
		return tt.Affine
	default:
		return false
	}
}

func isBorrowableAffineOwnerType(t Type) bool {
	t = StripAggregateStateType(t)
	// User-declared `linear struct` values are borrowable owners: a `&value`
	// borrow may be taken (e.g. to witness a held FsGuard at a guest call)
	// without consuming the value, and the existing borrowed-owner escape /
	// consume-ordering analysis keeps the must-consume obligation sound. The
	// builtin handle types (Thread/Task/MutexGuard) are intentionally excluded
	// (directProtocolLeakKind returns their specific kinds, not "linear value").
	if directProtocolLeakKind(t) == "linear value" {
		return true
	}
	// A user-declared `affine struct` (or a struct whose `__drop__` induces
	// affinity) is borrowable for the same reason, with one obligation fewer: a
	// borrow neither copies nor consumes the value, and it may still be dropped.
	// The same borrowed-owner analysis rejects a borrow used after its owner moves.
	// A `Pooled[T]` handle stays unborrowable (docs/69): release recycles its slot,
	// and the raw-interior-alias check only sees `ptr` read directly off the owner,
	// so a pointer read through a borrow would dangle undetected.
	if isUserDroppableAffineStructType(t) && !isRegionPoolHandleType(t) {
		return true
	}
	// An `extern resource` (docs/127 §3.2) is borrowable: `f(r: Name&)` lends the handle
	// without consuming it, and the scope-exit `__drop__` still releases it.
	if st, ok := t.(*StructType); ok && st != nil && st.Resource {
		return true
	}
	return isBuiltinProtocolOwnerType(t, "ThreadPool") || isBuiltinProtocolOwnerType(t, "TaskGroup")
}

func isUserDroppableAffineStructType(t Type) bool {
	switch tt := t.(type) {
	case *StructType:
		return tt != nil && tt.Affine && !tt.Builtin && tt.Droppable
	case *GenericInstanceType:
		base, ok := tt.Base.(*StructType)
		return ok && base != nil && base.Affine && !base.Builtin && base.Droppable
	default:
		return false
	}
}

func affineHandleKind(t Type) string {
	t = StripAggregateStateType(t)
	if !isAffineHandleType(t) {
		return "value containing linear handles"
	}
	switch tt := t.(type) {
	case *GenericInstanceType:
		if base, ok := tt.Base.(*StructType); ok {
			switch base.Name {
			case "Thread":
				return "thread handle"
			case "Task":
				return "task handle"
			case "MutexGuard":
				return "mutex guard"
			case "ThreadPool":
				return "thread pool owner"
			case "TaskGroup":
				return "task group owner"
			}
		}
	case *StructType:
		switch tt.Name {
		case "Thread":
			return "thread handle"
		case "Task":
			return "task handle"
		case "MutexGuard":
			return "mutex guard"
		case "ThreadPool":
			return "thread pool owner"
		case "TaskGroup":
			return "task group owner"
		}
	}
	return "linear value"
}

func (a *Analyzer) consumeAffineValueExpr(expr ast.Expr, expected Type, reason string) {
	if unionType, ok := expected.(*ErrorUnionType); ok && unionType != nil {
		expected = unionType.Value
	}
	if expr == nil || !a.containsAffineHandleValues(expected, map[string]bool{}) {
		return
	}
	if moved, ok := explicitMoveOperand(expr); ok {
		key, ok := a.lookupAffineValueKey(moved)
		if !ok {
			return
		}
		if a.currentAffineValues == nil {
			a.currentAffineValues = map[affineValueKey]affineValueState{}
		}
		if a.currentAffineValues[key].ScheduledForDefer {
			a.errorf(expr.Pos(), "linear value %q is already scheduled for deferred consumption by a `defer function` body; it must not be consumed again inline", affineValueDisplayName(moved))
			return
		}
		if a.rejectMoveOutOfDroppedField(moved) {
			return
		}
		a.recordAffineConsumption(key, reason)
		return
	}
	// A value-position `if` is a TernaryExpr whose branches may be ExprBlocks (docs/119 §4).
	// Each branch tail is moved into the destination, so each must satisfy the same rule as
	// a direct value: an explicit move is consumed, a bare affine name is rejected. Without
	// this, `x <- if k: q else: q` left q live and a later `move q` made two owners. The tail
	// of each arm of a value-position `match` is moved the same way.
	switch n := expr.(type) {
	case *ast.ParenExpr:
		a.consumeAffineValueExpr(n.Inner, expected, reason)
		return
	case *ast.TernaryExpr:
		a.consumeAffineTernaryBranches(n, expected, reason)
		return
	case *ast.MatchExpr:
		a.consumeAffineMatchArmTails(n, expected, reason)
		return
	case *ast.ExprBlock:
		if n.Value != nil {
			// The tail may move out a local of the block, `inner` of
			// `held: Token =` / `inner: Token = …` / `move inner`, so it is read in the
			// block's own scope, which has closed by the time the destination takes it.
			outer := a.currentScope
			if scope, ok := a.valueBlockScopes[n]; ok {
				a.currentScope = scope
			}
			a.consumeAffineValueExpr(n.Value, expected, reason)
			a.currentScope = outer
		}
		return
	}
	if _, ok := a.lookupAffineValueKey(expr); ok {
		affineType := expected
		if actual := a.exprType(expr); actual != nil && a.containsAffineHandleValues(actual, map[string]bool{}) {
			affineType = actual
		}
		a.errorf(expr.Pos(), "%s %q must be moved explicitly before %s", affineHandleKind(affineType), affineValueDisplayName(expr), reason)
	}
}

// consumeAffineTernaryBranches moves the branch of `x if cond else y` that runs into the
// destination. Exactly one branch runs, so each branch's tail is consumed from that branch's own
// state (ternaryBranchStart) and the two outcomes meet afterwards, as an `if` statement's
// branches do: a value only one branch moves is still owed on the path that took the other. A
// constant condition runs one branch only, and the other moves nothing.
func (a *Analyzer) consumeAffineTernaryBranches(n *ast.TernaryExpr, expected Type, reason string) {
	if constant, isConstant := a.evalConstBoolExpr(n.Cond); isConstant {
		if constant {
			a.consumeAffineValueExpr(n.Value, expected, reason)
		} else {
			a.consumeAffineValueExpr(n.Alt, expected, reason)
		}
		return
	}
	joined := a.cloneAffineValueStates()
	a.currentAffineValues = a.ternaryBranchStart(n, 0, joined)
	a.consumeAffineValueExpr(n.Value, expected, reason)
	valueBranch := a.currentAffineValues
	a.currentAffineValues = a.ternaryBranchStart(n, 1, joined)
	a.consumeAffineValueExpr(n.Alt, expected, reason)
	altBranch := a.currentAffineValues
	a.currentAffineValues = mergeAffineValueStates(mergeAffineValueStates(nil, valueBranch), altBranch)
}

func (a *Analyzer) recordAffineConsumption(key affineValueKey, reason string) {
	if a.currentAffineValues == nil {
		a.currentAffineValues = map[affineValueKey]affineValueState{}
	}
	state := a.currentAffineValues[key]
	if state.ConsumedBy == "" {
		state.ConsumedBy = reason
	}
	state.LiveProtocolType = nil
	state.LiveProtocolDescription = ""
	a.currentAffineValues[key] = state
	for existingKey, existingState := range a.currentAffineValues {
		if existingKey == key || existingKey.Root != key.Root {
			continue
		}
		if key.Path != "" && !affinePathContains(key.Path, existingKey.Path) {
			continue
		}
		existingState.LiveProtocolType = nil
		existingState.LiveProtocolDescription = ""
		if existingState.ConsumedBy == "" {
			existingState.ConsumedBy = reason
		}
		a.currentAffineValues[existingKey] = existingState
	}
	a.settleTakenApartOwners(key)
	a.invalidateTiedRegionRefs(key, reason)
	// Match payload binders are ownership aliases, not independent values.  A
	// binder such as `taken` may still have a local affine state created while
	// analyzing the arm, but consuming `move taken` records the source as
	// `job.thread`.  Propagate that consumption to the alias root as well so
	// scope-exit/drop checks do not mistake the binder for a second live owner.
	if a.currentValueBindings == nil || key.Root == nil {
		return
	}
	for aliasRoot, bound := range a.currentValueBindings {
		if aliasRoot == nil || bound == nil {
			continue
		}
		// Ordinary immutable locals also appear in currentValueBindings, but
		// consuming their initializer is a transfer INTO the new local and must
		// not mark that destination consumed.  Only match-pattern binders are
		// aliases introduced by destructuring the already-owned source.
		if _, patternBinder := aliasRoot.Node.(*ast.MatchBindPattern); !patternBinder {
			continue
		}
		boundKey, ok := a.lookupAffineValueKey(bound)
		if !ok || boundKey.Root != key.Root || !affinePathContains(key.Path, boundKey.Path) {
			continue
		}
		aliasKey := affineValueKey{Root: aliasRoot}
		aliasState := a.currentAffineValues[aliasKey]
		aliasState.LiveProtocolType = nil
		aliasState.LiveProtocolDescription = ""
		if aliasState.ConsumedBy == "" {
			aliasState.ConsumedBy = reason
		}
		a.currentAffineValues[aliasKey] = aliasState
	}
}

func (a *Analyzer) consumeHandledErrorUnionExpr(expr ast.Expr, unionType *ErrorUnionType, reason string) {
	if expr == nil || unionType == nil || !a.containsAffineHandleValues(unionType, map[string]bool{}) {
		return
	}
	key, ok := a.lookupAffineValueKey(expr)
	if !ok {
		return
	}
	a.recordAffineConsumption(key, reason)
}

func (a *Analyzer) lookupProtocolTargetKey(expr ast.Expr) (affineValueKey, bool) {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return a.lookupProtocolTargetKey(n.Inner)
	case *ast.MoveExpr:
		return a.lookupProtocolTargetKey(n.Operand)
	case *ast.CastExpr:
		return a.lookupProtocolTargetKey(n.Operand)
	case *ast.AddrOfExpr:
		if key, ok := a.lookupAffineValueKey(n.Operand); ok {
			return key, true
		}
		return a.lookupBorrowedOwnerRefKey(n.Operand)
	default:
		if key, ok := a.lookupBorrowedOwnerRefKey(expr); ok {
			return key, true
		}
		return a.lookupAffineValueKey(expr)
	}
}

func (a *Analyzer) clearAffineValueTarget(expr ast.Expr) {
	key, ok := a.lookupAffineValueKey(expr)
	if !ok || a.currentAffineValues == nil {
		return
	}
	for existing := range a.currentAffineValues {
		if existing.Root != key.Root {
			continue
		}
		if key.Path == "" {
			delete(a.currentAffineValues, existing)
			continue
		}
		if existing.Path == key.Path || strings.HasPrefix(existing.Path, key.Path+".") {
			delete(a.currentAffineValues, existing)
		}
	}
}

func (a *Analyzer) lookupAffineValueState(expr ast.Expr) (affineValueState, bool) {
	key, ok := a.lookupAffineValueKey(expr)
	if !ok {
		return affineValueState{}, false
	}
	return a.lookupAffineValueStateForKey(key)
}

func (a *Analyzer) lookupAffineValueStateForKey(key affineValueKey) (affineValueState, bool) {
	if a.currentAffineValues == nil {
		return affineValueState{}, false
	}
	state, ok := a.currentAffineValues[key]
	if ok && state.ConsumedBy != "" {
		return state, true
	}
	// Several related paths may be consumed; pick the one with the smallest path so the state
	// behind a use-after-move diagnostic is the same every run (the map order is not).
	var best affineValueState
	bestPath, found := "", false
	for existing, existingState := range a.currentAffineValues {
		if existing.Root != key.Root {
			continue
		}
		if existingState.ConsumedBy != "" && (affinePathContains(existing.Path, key.Path) || affinePathContains(key.Path, existing.Path)) {
			if !found || existing.Path < bestPath {
				best, bestPath, found = existingState, existing.Path, true
			}
		}
	}
	return best, found
}

func (a *Analyzer) lookupAffineValueKey(expr ast.Expr) (affineValueKey, bool) {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return a.lookupAffineValueKey(n.Inner)
	case *ast.MoveExpr:
		return a.lookupAffineValueKey(n.Operand)
	case *ast.CastExpr:
		return a.lookupAffineValueKey(n.Operand)
	case *ast.Ident:
		if a.currentScope == nil {
			return affineValueKey{}, false
		}
		sym, ok := a.currentScope.Lookup(n.Name)
		if !ok {
			return affineValueKey{}, false
		}
		if sym.Kind != SymbolLocal && sym.Kind != SymbolParam {
			return affineValueKey{}, false
		}
		// A packed-enum match body may receive a refined variant-view symbol that
		// deliberately shadows the scrutinee (for example, `job` becomes a
		// `Job.Run` view so its payload fields are visible).  The view does not own
		// a second value: its AliasOf symbol owns the same storage.  Resolve the
		// affine root through that ownership alias before handling ordinary value
		// bindings, otherwise `move job.thread` discharges only the view root and
		// leaves the original scrutinee's payload obligation live.
		if _, packedView := sym.Type.(*PackedVariantViewType); packedView && sym.AliasOf != nil {
			return affineValueKey{Root: sym.AliasOf}, true
		}
		// Match binders are immutable ownership aliases.  In particular, a
		// packed-enum arm such as `Job.Run(thread: taken)` binds `taken` to the
		// affine payload path `job.thread`; consuming `taken` must therefore
		// discharge the payload stored in `job`, not create an unrelated affine
		// root for the arm-local binder.  Ordinary immutable locals are different:
		// their initializer is a transfer INTO the new local, so they retain their
		// own affine root and must not resolve back to the initializer here.
		_, patternBinder := sym.Node.(*ast.MatchBindPattern)
		if patternBinder && a.currentValueBindings != nil {
			if bound, boundOK := a.currentValueBindings[sym]; boundOK && bound != nil {
				if boundKey, keyOK := a.lookupAffineValueKey(bound); keyOK {
					return boundKey, true
				}
			}
		}
		return affineValueKey{Root: sym}, true
	case *ast.FieldExpr:
		base, ok := a.lookupAffineValueKey(n.Object)
		if !ok {
			return affineValueKey{}, false
		}
		objType := a.placeType(n.Object, base)
		// A packed-enum match refines the scrutinee to a variant view for the
		// arm.  Payload labels are not common fields on the enum's base type,
		// but they are real affine paths in that refined view (for example
		// `job.thread`).  Resolve this before the ordinary field lookup so the
		// ownership alias tracker does not emit a misleading "no common field"
		// diagnostic while recording a pattern binder.
		if viewType, viewOK := a.lookupRefinedPackedVariantView(n.Object); viewOK {
			if _, fieldOK := viewType.Field(n.Field); fieldOK {
				if base.Path == "" {
					base.Path = n.Field
				} else {
					base.Path = base.Path + "." + n.Field
				}
				return base, true
			}
		}
		if enumType, plain := objType.(*EnumType); plain && a.enumPayloadCarriesProtocol(enumType, n.Field) {
			base.Path = joinAffinePath(base.Path, n.Field)
			return base, true
		}
		field, ok := a.lookupField(objType, n.Field, n.Pos())
		if !ok || !a.containsAffineHandleValues(field.Type, map[string]bool{}) {
			return affineValueKey{}, false
		}
		if base.Path == "" {
			base.Path = n.Field
		} else {
			base.Path = base.Path + "." + n.Field
		}
		return base, true
	case *ast.IndexExpr:
		if n.Fallback != nil {
			return affineValueKey{}, false
		}
		base, ok := a.lookupAffineValueKey(n.Object)
		if !ok {
			return affineValueKey{}, false
		}
		objType := a.placeType(n.Object, base)
		if field, ok := a.tupleFieldAtIndex(objType, n.Index); ok {
			if !a.containsAffineHandleValues(field.Type, map[string]bool{}) {
				return affineValueKey{}, false
			}
			base.Path = joinAffinePath(base.Path, field.Name)
			return base, true
		}
		if elemType, ok := affineIndexedElemType(objType); ok && a.containsTrackedProtocolCarrierValues(elemType, map[string]bool{}) {
			return base, true
		}
		return affineValueKey{}, false
	default:
		return affineValueKey{}, false
	}
}

func affinePathContains(ancestor, descendant string) bool {
	if ancestor == "" {
		return true
	}
	if descendant == ancestor {
		return true
	}
	if strings.HasPrefix(descendant, ancestor+".") {
		return true
	}
	if strings.HasPrefix(descendant, ancestor+"[") {
		return true
	}
	return false
}

// rejectAffineIndexOverwrite catches `c[i] <- v` where c's element type contains affine
// handles: the OLD element at index i is overwritten (dropped) without being consumed. Since
// affine containers are tracked at root granularity, the dropped element silently escapes its
// must-consume obligation. (Compiler-internal index-fill lowerings live in the backend and are
// never re-analyzed here, so this only constrains user-written indexed assignment.)
func (a *Analyzer) rejectAffineIndexOverwrite(target ast.Expr) {
	idx, ok := target.(*ast.IndexExpr)
	if !ok || idx.Object == nil || idx.Fallback != nil {
		return
	}
	objType := a.exprType(idx.Object)
	if objType == nil {
		objType = a.analyzeExpr(idx.Object)
	}
	elemType, ok := affineIndexedElemType(objType)
	if !ok {
		return
	}
	a.rejectAffineElementDrop(idx.Object, elemType, "indexed assignment")
}

func affineIndexedElemType(t Type) (Type, bool) {
	switch tt := t.(type) {
	case *ArrayType:
		return tt.Elem, true
	case *DArrayType:
		return tt.Elem, true
	case *ViewType:
		return tt.Elem, true
	case *RefType:
		return affineIndexedElemType(tt.Elem)
	default:
		return nil, false
	}
}

func affineValueDisplayName(expr ast.Expr) string {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return affineValueDisplayName(n.Inner)
	case *ast.MoveExpr:
		return affineValueDisplayName(n.Operand)
	case *ast.CastExpr:
		return affineValueDisplayName(n.Operand)
	case *ast.Ident:
		return n.Name
	case *ast.FieldExpr:
		base := affineValueDisplayName(n.Object)
		if base == "" {
			return n.Field
		}
		return base + "." + n.Field
	case *ast.IndexExpr:
		if index, ok := n.Index.(*ast.IntLit); ok {
			return affineValueDisplayName(n.Object) + "[" + index.Value + "]"
		}
		return "<value>"
	default:
		return "<value>"
	}
}

func explicitMoveOperand(expr ast.Expr) (ast.Expr, bool) {
	switch n := expr.(type) {
	case *ast.ParenExpr:
		return explicitMoveOperand(n.Inner)
	case *ast.MoveExpr:
		return n.Operand, true
	default:
		return nil, false
	}
}

func (a *Analyzer) analyzeCondExpr(expr ast.Expr) Type {
	return a.analyzeCondExprInScope(expr, a.currentScope)
}

func (a *Analyzer) analyzeCondExprInScope(expr ast.Expr, scope *Scope) Type {
	saved := a.currentScope
	a.currentScope = scope
	defer func() { a.currentScope = saved }()

	switch n := expr.(type) {
	case *ast.ParenExpr:
		return a.analyzeCondExprInScope(n.Inner, scope)
	case *ast.UnaryExpr:
		if n.Op == lexer.TOKEN_NOT {
			operand := a.analyzeCondExprInScope(n.Operand, scope)
			if !IsBoolType(operand) {
				a.errorf(n.Pos(), "not operator requires bool operand")
			}
			return a.namedTypes["bool"]
		}
		return a.analyzeExpr(n)
	case *ast.BinaryExpr:
		switch n.Op {
		case lexer.TOKEN_AND:
			left := a.analyzeCondExprInScope(n.Left, scope)
			rightScope := a.refinedScopeForCondition(scope, n.Left, true)
			if a.shortCircuitStablePredicate(n.Left) {
				a.recordSMTAssertFactInScope(rightScope, smtFactExprForCondition(n.Left, true))
			}
			right := a.analyzeCondExprInScope(n.Right, rightScope)
			if !IsBoolType(left) || !IsBoolType(right) {
				a.errorf(n.Pos(), "logical operator requires bool operands")
			}
			return a.namedTypes["bool"]
		case lexer.TOKEN_OR:
			left := a.analyzeCondExprInScope(n.Left, scope)
			rightScope := a.refinedScopeForCondition(scope, n.Left, false)
			if a.shortCircuitStablePredicate(n.Left) {
				a.recordSMTAssertFactInScope(rightScope, smtFactExprForCondition(n.Left, false))
			}
			right := a.analyzeCondExprInScope(n.Right, rightScope)
			if !IsBoolType(left) || !IsBoolType(right) {
				a.errorf(n.Pos(), "logical operator requires bool operands")
			}
			return a.namedTypes["bool"]
		default:
			return a.analyzeExpr(n)
		}
	default:
		return a.analyzeExpr(expr)
	}
}
