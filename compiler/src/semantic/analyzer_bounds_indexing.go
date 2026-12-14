package semantic

import (
	"maps"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

type indexBoundFact struct {
	Upper string
	// NonNeg records that the index is provably >= 0. An upper-bound proof
	// (i < count) is NOT sufficient for a SIGNED index, because a negative value
	// still satisfies i < count and would index out of bounds. Unsigned index
	// types are non-negative by construction; signed indices need this flag set
	// by a `0..<` loop start or an explicit i >= 0 / i > -1 guard.
	NonNeg bool
}

func cloneIndexBoundFacts(src map[string]indexBoundFact) map[string]indexBoundFact {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]indexBoundFact, len(src))
	for name, fact := range src {
		out[name] = fact
	}
	return out
}

// enterFunctionBoundsFacts starts a body walk with no name-keyed bounds facts and returns the
// restore for the enclosing walk. These relations are analyzer fields keyed by binding NAME, saved
// only around blocks and loops, so without this a body analyzed after (or inside, for an on-demand
// summary inference) another function reads that function's `i < xs.count`, `n == xs.count` or
// static view lengths for its own same-named bindings: an unsound bounds proof that also depends on
// which body happened to be analyzed before.
func (a *Analyzer) enterFunctionBoundsFacts() func() {
	savedBounds, savedBoundsShared := a.currentIndexBounds, a.indexBoundsShared
	savedEqual, savedEqualShared := a.currentBoundEqual, a.boundEqualShared
	savedViewLen, savedViewMutable := a.currentViewStaticLen, a.currentViewMutable
	a.currentIndexBounds, a.indexBoundsShared = nil, false
	a.currentBoundEqual, a.boundEqualShared = nil, false
	a.currentViewStaticLen, a.currentViewMutable = map[string]int64{}, nil
	return func() {
		a.currentIndexBounds, a.indexBoundsShared = savedBounds, savedBoundsShared
		a.currentBoundEqual, a.boundEqualShared = savedEqual, savedEqualShared
		a.currentViewStaticLen, a.currentViewMutable = savedViewLen, savedViewMutable
	}
}

// ownIndexBounds makes currentIndexBounds safe to write: a map still shared with an enclosing
// block's saved state is replaced by a private copy first.
func (a *Analyzer) ownIndexBounds() {
	if a.indexBoundsShared {
		a.currentIndexBounds = cloneIndexBoundFacts(a.currentIndexBounds)
		a.indexBoundsShared = false
	}
}

// ownBoundEqual is ownIndexBounds for currentBoundEqual (a deep copy: writers edit the inner sets).
func (a *Analyzer) ownBoundEqual() {
	if a.boundEqualShared {
		a.currentBoundEqual = cloneBoundEqual(a.currentBoundEqual)
		a.boundEqualShared = false
	}
}

// cloneBoundEqual deep-copies the bound-equality adjacency so a branch/loop scope edits its own
// copy (mirrors cloneIndexBoundFacts; rides the same save/restore sites).
func cloneBoundEqual(src map[string]map[string]bool) map[string]map[string]bool {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]map[string]bool, len(src))
	for k, neighbors := range src {
		cp := make(map[string]bool, len(neighbors))
		for n := range neighbors {
			cp[n] = true
		}
		out[k] = cp
	}
	return out
}

// recordBoundEqual adds a symmetric `x == y` fact between two canonical upper-bound expression
// strings. Empty or self equalities are ignored.
func (a *Analyzer) recordBoundEqual(x, y string) {
	if x == "" || y == "" || x == y {
		return
	}
	a.ownBoundEqual()
	if a.currentBoundEqual == nil {
		a.currentBoundEqual = map[string]map[string]bool{}
	}
	if a.currentBoundEqual[x] == nil {
		a.currentBoundEqual[x] = map[string]bool{}
	}
	if a.currentBoundEqual[y] == nil {
		a.currentBoundEqual[y] = map[string]bool{}
	}
	a.currentBoundEqual[x][y] = true
	a.currentBoundEqual[y][x] = true
}

// boundExprEqual reports whether two upper-bound expression strings are provably equal under the
// current flow-sensitive equivalence relation (reflexive + transitive closure via a small BFS). The
// relation is tiny in practice, so the unbounded walk is cheap and need not be memoized globally.
func (a *Analyzer) boundExprEqual(x, y string) bool {
	if x == y {
		return true
	}
	if len(a.currentBoundEqual) == 0 || x == "" || y == "" {
		return false
	}
	visited := map[string]bool{x: true}
	queue := []string{x}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for next := range a.currentBoundEqual[cur] {
			if next == y {
				return true
			}
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// invalidateBoundEqualReferencingBase drops every equality fact mentioning a mutated base, so a
// `n == xs.count` fact cannot survive an `xs.push(..)` that changes the count. Called from the same
// invalidation functions as the index-bound facts (so it shares their mutation-site coverage).
func (a *Analyzer) invalidateBoundEqualReferencingBase(base string) {
	if a == nil || len(a.currentBoundEqual) == 0 || base == "" {
		return
	}
	a.ownBoundEqual()
	for key, neighbors := range a.currentBoundEqual {
		if indexBoundUpperReferencesBase(key, base) {
			delete(a.currentBoundEqual, key)
			continue
		}
		for n := range neighbors {
			if indexBoundUpperReferencesBase(n, base) {
				delete(neighbors, n)
			}
		}
		if len(neighbors) == 0 {
			delete(a.currentBoundEqual, key)
		}
	}
}

func cloneViewStaticLen(src map[string]int64) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	if len(src) >= 16 {
		return maps.Clone(src)
	}
	out := make(map[string]int64, len(src))
	for name, length := range src {
		out[name] = length
	}
	return out
}

func cloneViewMutable(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	if len(src) >= 16 {
		return maps.Clone(src)
	}
	out := make(map[string]bool, len(src))
	for name, mut := range src {
		out[name] = mut
	}
	return out
}

// constSliceLength returns the statically-known element count of a slice when
// both bounds const-evaluate to non-negative integers with start <= end. The
// resulting view then carries a provable length for zero-cost constant indexing.
func (a *Analyzer) constSliceLength(expr *ast.SliceExpr) (int64, bool) {
	if expr == nil {
		return 0, false
	}
	start, startOK := a.evalConstExpr(expr.Start)
	end, endOK := a.evalConstExpr(expr.End)
	if !startOK || !endOK || start.Kind != ConstInt || end.Kind != ConstInt {
		return 0, false
	}
	if start.Int < 0 || end.Int < start.Int {
		return 0, false
	}
	return end.Int - start.Int, true
}

// applyViewStaticLenForCondition records static-length facts for views bound by
// `if arr[a:b] is s:` conditions, so constant inner indexing inside the
// truthy block is provably in bounds. Runs inside the block's scoped fact map.
func (a *Analyzer) applyViewStaticLenForCondition(cond ast.Expr, truthy bool) {
	if a == nil || !truthy {
		return
	}
	switch n := stripOptimizationParens(cond).(type) {
	case *ast.OptionalBindExpr:
		if n.Name == "" || n.Name == "_" {
			return
		}
		a.recordViewStaticLenBinding(n.Name, n.Value, a.exprType(n.Value))
	case *ast.BinaryExpr:
		if n.Op == lexer.TOKEN_AND && truthy {
			a.applyViewStaticLenForCondition(n.Left, true)
			a.applyViewStaticLenForCondition(n.Right, true)
		}
	}
}

// recordViewStaticLenBinding records facts for a freshly-bound view variable
// produced by a slice: its statically-known length (for constant bounds, so
// inner constant indexing is zero-cost) and its mutability. A sliced view is
// writable iff its source is writable (and, where a frozen notion exists, not
// frozen); writing through a view of an immutable source is rejected.
func (a *Analyzer) recordViewStaticLenBinding(name string, value ast.Expr, bindingType Type) {
	if a == nil || name == "" || value == nil {
		return
	}
	inner := stripOptimizationParens(value)
	if get, ok := inner.(*ast.GetExpr); ok && get != nil {
		// `x = get arr[a:b]` carries the bounded view's facts to x.
		inner = stripOptimizationParens(get.Value)
	}
	slice, ok := inner.(*ast.SliceExpr)
	if !ok {
		// A binding to a non-slice expression clears any stale view facts.
		delete(a.currentViewStaticLen, name)
		delete(a.currentViewMutable, name)
		return
	}
	switch StripAggregateStateType(bindingType).(type) {
	case *ViewType:
	default:
		delete(a.currentViewStaticLen, name)
		delete(a.currentViewMutable, name)
		return
	}
	// A bounded view inherits the source's write capability.
	if a.currentViewMutable == nil {
		a.currentViewMutable = make(map[string]bool)
	}
	a.currentViewMutable[name] = a.sliceSourceWritable(slice.Object)
	if length, ok := a.constSliceLength(slice); ok {
		if a.currentViewStaticLen == nil {
			a.currentViewStaticLen = make(map[string]int64)
		}
		a.currentViewStaticLen[name] = length
		return
	}
	delete(a.currentViewStaticLen, name)
}

// sliceSourceWritable reports whether a slice's source permits writes through
// the resulting view. Mutability flows from the source; the frozen downgrade is
// applied only where a frozen notion exists today (packed / tree stores) — plain
// arrays and darrays carry no frozen state yet, so they pass through.
func (a *Analyzer) sliceSourceWritable(source ast.Expr) bool {
	if a == nil || source == nil {
		return false
	}
	// Unlike an assignment target, a slice carries its capability out of
	// this expression. Check the binding before exporting write access.
	if id, ok := stripMutationTargetExpr(source).(*ast.Ident); ok && a.currentScope != nil {
		if sym, found := a.currentScope.Lookup(id.Name); found {
			switch t := sym.Type.(type) {
			case *ArrayType, *DArrayType:
				return sym.Mutable
			case *ViewType:
				return t.Mutable
			}
		}
	}
	return a.mutationPathWritable(source)
}

// rangeEndIndexUpperBound is the upper bound a `0..<end` loop variable inherits. For
// `end = x + 1` with a proven `x < bound`, the variable is at most x, so it is below
// bound too; x + 1 cannot overflow because x is below a container length.
func (a *Analyzer) rangeEndIndexUpperBound(end ast.Expr) string {
	if sum, ok := stripOptimizationParens(end).(*ast.BinaryExpr); ok && sum != nil && sum.Op == lexer.TOKEN_PLUS {
		if one, constant := a.constIntValue(sum.Right); constant && one == 1 {
			if last, isName := stripOptimizationParens(sum.Left).(*ast.Ident); isName && last != nil {
				if fact, known := a.currentIndexBounds[last.Name]; known && fact.Upper != "" {
					return fact.Upper
				}
			}
		}
	}
	return optimizationExprString(end)
}

// saveIndexBoundsForShortCircuit keeps the index facts a logical chain adds to its
// right operands inside that chain. The returned function restores the outer facts,
// minus any that a write inside the chain invalidated.
func (a *Analyzer) saveIndexBoundsForShortCircuit() func() {
	savedIndexBounds, savedIndexBoundsShared := a.currentIndexBounds, a.indexBoundsShared
	savedBoundEqual, savedBoundEqualShared := a.currentBoundEqual, a.boundEqualShared
	a.indexBoundsShared, a.boundEqualShared = true, true
	return func() {
		chainIndexBounds, chainBoundEqual := a.currentIndexBounds, a.currentBoundEqual
		a.currentIndexBounds, a.indexBoundsShared = savedIndexBounds, savedIndexBoundsShared
		a.currentBoundEqual, a.boundEqualShared = savedBoundEqual, savedBoundEqualShared
		for name, fact := range savedIndexBounds {
			if survived, ok := chainIndexBounds[name]; !ok || survived != fact {
				a.ownIndexBounds()
				delete(a.currentIndexBounds, name)
			}
		}
		for key, neighbors := range savedBoundEqual {
			for neighbor := range neighbors {
				if !chainBoundEqual[key][neighbor] {
					a.ownBoundEqual()
					delete(a.currentBoundEqual[key], neighbor)
				}
			}
			if len(a.currentBoundEqual[key]) == 0 {
				delete(a.currentBoundEqual, key)
			}
		}
	}
}

func (a *Analyzer) applyIndexBoundsFactsForCondition(cond ast.Expr, truthy bool) {
	a.collectBoundEqualitiesForCondition(cond, truthy)
	facts := indexBoundsFactsForCondition(cond, truthy)
	if len(facts) == 0 {
		return
	}
	a.ownIndexBounds()
	if a.currentIndexBounds == nil {
		a.currentIndexBounds = make(map[string]indexBoundFact, len(facts))
	}
	for name, fact := range facts {
		existing := a.currentIndexBounds[name]
		if fact.Upper != "" {
			existing.Upper = fact.Upper
		}
		if fact.NonNeg {
			existing.NonNeg = true
		}
		if existing.Upper == "" && !existing.NonNeg {
			continue
		}
		a.currentIndexBounds[name] = existing
	}
}

// invalidateIndexBoundsForAssignedTarget drops cached index-bounds proofs that a
// reassignment could falsify (deep audit #5): reassigning the index variable
// itself, or reassigning a container that some proof's upper bound refers to.
// Without this, `if i < arr.count: ... i <- i + 99; arr[i]` keeps treating the
// index as in-bounds.
func (a *Analyzer) invalidateIndexBoundsForAssignedTarget(target ast.Expr) {
	if a == nil || len(a.currentIndexBounds) == 0 || target == nil {
		return
	}
	base := optimizationExprString(target)
	if base == "" {
		return
	}
	// If the index variable itself is reassigned, its upper-bound proof no longer
	// holds for the new value.
	a.ownIndexBounds()
	delete(a.currentIndexBounds, base)
	// A reassigned view binding may no longer be the slice that established its
	// static length / mutability.
	delete(a.currentViewStaticLen, base)
	delete(a.currentViewMutable, base)
	a.invalidateIndexBoundsReferencingBase(base)
	a.invalidateBoundEqualReferencingBase(base)
}

// invalidateIndexBoundsForContainer drops proofs whose upper bound refers to a
// container that was just mutated (push/extend/reserve/clear/truncate), since the
// container's count/len changed (deep audit #5).
func (a *Analyzer) invalidateIndexBoundsForContainer(container ast.Expr) {
	if a == nil || len(a.currentIndexBounds) == 0 || container == nil {
		return
	}
	base := optimizationExprString(container)
	a.invalidateIndexBoundsReferencingBase(base)
	a.invalidateBoundEqualReferencingBase(base)
}

func (a *Analyzer) invalidateIndexBoundsReferencingBase(base string) {
	if a == nil || len(a.currentIndexBounds) == 0 || base == "" {
		return
	}
	a.ownIndexBounds()
	for name, fact := range a.currentIndexBounds {
		if indexBoundUpperReferencesBase(fact.Upper, base) {
			delete(a.currentIndexBounds, name)
		}
	}
}

// indexBoundUpperReferencesBase reports whether an upper-bound string is derived
// from a given container/index base, with an identifier boundary so that base
// "arr" matches "arr.count" but not "array.count".
func indexBoundUpperReferencesBase(upper, base string) bool {
	if upper == "" || base == "" {
		return false
	}
	if upper == base {
		return true
	}
	if !strings.HasPrefix(upper, base) {
		return false
	}
	c := upper[len(base)]
	isIdentChar := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	return !isIdentChar
}

// collectBoundEqualitiesForCondition records `A == B` equality facts from a truthy branch guard (and
// the same under conjunction). Only the truthy branch of an `==` establishes equality; a falsy `==`
// or any `!=` tells us inequality, which carries no usable upper-bound equivalence, so it is ignored.
func (a *Analyzer) collectBoundEqualitiesForCondition(cond ast.Expr, truthy bool) {
	switch n := stripOptimizationParens(cond).(type) {
	case *ast.UnaryExpr:
		if n.Op == lexer.TOKEN_NOT {
			a.collectBoundEqualitiesForCondition(n.Operand, !truthy)
		}
	case *ast.BinaryExpr:
		switch n.Op {
		case lexer.TOKEN_AND:
			if truthy {
				a.collectBoundEqualitiesForCondition(n.Left, true)
				a.collectBoundEqualitiesForCondition(n.Right, true)
			}
		case lexer.TOKEN_EQEQ:
			if truthy {
				a.recordBoundEqual(optimizationExprString(n.Left), optimizationExprString(n.Right))
			}
		}
	}
}
