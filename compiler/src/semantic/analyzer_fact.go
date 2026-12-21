package semantic

import (
	"sort"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// hypothesisFact is the ONE common type for a logical hypothesis carried by the verifier. It unifies
// the previously divergent SMT-fact sources (per-scope integer range facts in `rangeFacts` and the
// flow-local assert facts in `smtAssertFacts`) behind a single contract:
//
//   - hypotheses(tr) renders the fact into zero or more SMT `(assert …)` lines for the hypothesis list.
//   - deps() reports the structural roots whose mutation invalidates the fact.
//
// Storage stays where it was (each scope still owns its `rangeFacts` map and `smtAssertFacts` slice —
// those are mutated in many places and rewriting them would not be behavior-preserving). The win is at
// the rendering and invalidation BOUNDARY: both kinds now expose one interface, a single renderer
// (renderHypothesisFacts) walks the scope chain identically for both, and a single dependency
// predicate (factInvalidatedBy) decides invalidation. This removes the divergence the audit flagged
// while keeping the produced hypotheses, the invalidated set, and the proof outcomes byte-identical.
//
// The interface intentionally leaves room for richer propositions (e.g. relational or quantified facts)
// to be added later by implementing the same two methods.
type hypothesisFact interface {
	// hypotheses renders this fact into SMT `(assert …)` lines (each newline-terminated). It may emit
	// zero lines (an open/empty range fact, or an assert whose expression cannot be translated).
	hypotheses(tr *smtTranslator) []string
	// deps reports the structural roots that, when mutated, invalidate this fact. A nil/empty map means
	// "no identifiable root" — a conservative caller clears such facts on any unattributable mutation.
	deps() map[string]bool
}

// rangeHypothesisFact wraps a single per-scope integer range fact (`name` bounded by `r`). Its only
// dependency is the subject variable itself: a range fact is a concrete interval snapshot with no live
// symbolic dependence on other variables (docs/90 brick 90-11), so only a write to `name` stales it.
type rangeHypothesisFact struct {
	name string
	r    numRange
}

func (f rangeHypothesisFact) hypotheses(tr *smtTranslator) []string {
	if tr == nil || (!f.r.loKnown && !f.r.hiKnown) {
		return nil
	}
	tr.decls[f.name] = true
	return tr.rangeBoundHypotheses(f.name, f.r)
}

func (f rangeHypothesisFact) deps() map[string]bool {
	if f.name == "" {
		return nil
	}
	return map[string]bool{f.name: true}
}

// assertHypothesisFact wraps a flow-local assert fact (a branch guard, proven invariant/assertion, or
// exact-assignment equality). It renders by translating its boolean expression and carries the dep roots
// already computed at record time.
type assertHypothesisFact struct {
	fact smtFact
}

func (f assertHypothesisFact) hypotheses(tr *smtTranslator) []string {
	if tr == nil || f.fact.Expr == nil {
		return nil
	}
	// A top-level `value is Variant(binders)` path fact also equates each in-scope binder with the
	// payload it denotes (only here: never inside a goal or under negation).
	if bin, ok := stripOptimizationParens(f.fact.Expr).(*ast.BinaryExpr); ok && bin.Op == lexer.TOKEN_IS {
		if h, ok := tr.enumIsFactTerm(bin, f.fact.Binders); ok {
			return []string{"(assert " + h + ")\n"}
		}
	}
	if h, ok := tr.boolTerm(f.fact.Expr, nil); ok {
		return []string{"(assert " + h + ")\n"}
	}
	return nil
}

// A false disjunction establishes that every arm evaluated to false. Store
// comparisons of immutable view lengths independently, so writes to roots
// used by other arms cannot discard these facts. Other comparisons may
// depend on data an opaque arm changed while evaluating the guard.
func (a *Analyzer) recordFalseGuardHeaderFacts(scope *Scope, expr ast.Expr, pins map[string]*Symbol) {
	neg, ok := stripOptimizationParens(expr).(*ast.UnaryExpr)
	if !ok || neg.Op != lexer.TOKEN_NOT || neg.LoweredCall != nil {
		return
	}
	disjunction, ok := stripOptimizationParens(neg.Operand).(*ast.BinaryExpr)
	if !ok || disjunction.Op != lexer.TOKEN_OR || disjunction.LoweredCall != nil {
		return
	}
	a.recordFalseHeaderArm(scope, disjunction, pins)
}

func (a *Analyzer) recordFalseHeaderArm(scope *Scope, arm ast.Expr, pins map[string]*Symbol) {
	arm = stripOptimizationParens(arm)
	if clause, ok := arm.(*ast.BinaryExpr); ok && clause.Op == lexer.TOKEN_OR && clause.LoweredCall == nil {
		a.recordFalseHeaderArm(scope, clause.Left, pins)
		a.recordFalseHeaderArm(scope, clause.Right, pins)
		return
	}
	comparison := arm
	if neg, ok := arm.(*ast.UnaryExpr); ok && neg.Op == lexer.TOKEN_NOT && neg.LoweredCall == nil {
		comparison = neg.Operand
	}
	if a.headerComparison(comparison, pins, true) {
		a.appendSMTFact(scope, smtFactExprForCondition(arm, false))
	}
}

// Element writes leave the header intact. This recognizes comparisons of
// lengths with each other or with compile-time integer constants, never
// comparisons that read elements of an aliased container.
func (a *Analyzer) headerComparison(expr ast.Expr, pins map[string]*Symbol, immutableOnly bool) bool {
	b, ok := stripOptimizationParens(expr).(*ast.BinaryExpr)
	if !ok || b.LoweredCall != nil || !isNumericComparisonOperator(b.Op) {
		return false
	}
	hasHeader := false
	for _, side := range []ast.Expr{b.Left, b.Right} {
		side = stripOptimizationParens(side)
		if a.constantIntegerOperand(side) {
			continue
		}
		hasHeader = true
		field, ok := side.(*ast.FieldExpr)
		if !ok || field.Safe || (field.Field != "len" && field.Field != "count") {
			return false
		}
		if immutableOnly {
			typ := a.immutableHeaderPathType(field.Object, func(name string) *Symbol { return pins[name] })
			if _, view := typ.(*ViewType); !view {
				return false
			}
			continue
		}
		if !a.storedHeader(field, pins) {
			return false
		}
	}
	return hasHeader
}

// An element store changes no header, also not one read through a reference or
// held in a field of an immutable binding.
func (a *Analyzer) storedHeader(field *ast.FieldExpr, pins map[string]*Symbol) bool {
	owner := stripOptimizationParens(field.Object)
	id, direct := owner.(*ast.Ident)
	for path, nested := owner.(*ast.FieldExpr); nested && !path.Safe; path, nested = owner.(*ast.FieldExpr) {
		owner = stripOptimizationParens(path.Object)
	}
	root, named := owner.(*ast.Ident)
	if !named || pins[root.Name] == nil || (!direct && symbolRootMutable(pins[root.Name])) {
		return false
	}
	headerType := a.exprType(field.Object)
	if direct {
		headerType = pins[id.Name].Type
	}
	switch stripRefForBounds(headerType).(type) {
	case *ViewType, *DArrayType:
		return true
	}
	return false
}

// headerArithmetic recognizes a fact built only from lengths, integer and boolean
// bindings held by value, and constants. It reads no element and nothing through a
// reference, so an element store, whatever it aliases, leaves it true.
func (a *Analyzer) headerArithmetic(expr ast.Expr, pins map[string]*Symbol) bool {
	switch n := stripOptimizationParens(expr).(type) {
	case *ast.IntLit, *ast.BoolLit:
		return true
	case *ast.UnaryExpr:
		return (n.Op == lexer.TOKEN_NOT || n.Op == lexer.TOKEN_MINUS) && a.headerArithmetic(n.Operand, pins)
	case *ast.BinaryExpr:
		return n.LoweredCall == nil && a.headerArithmetic(n.Left, pins) && a.headerArithmetic(n.Right, pins)
	case *ast.Ident:
		if a.constantIntegerOperand(n) {
			return true
		}
		sym := pins[n.Name]
		if sym == nil {
			return false
		}
		_, _, integer := smtIntWidthSign(sym.Type)
		return integer || IsBoolType(sym.Type)
	case *ast.FieldExpr:
		return !n.Safe && (n.Field == "len" || n.Field == "count") && a.storedHeader(n, pins)
	}
	return false
}

// A literal or a named compile-time integer constant: no write can change it,
// so a comparison with it stays true wherever the other side does.
func (a *Analyzer) constantIntegerOperand(expr ast.Expr) bool {
	if _, literal := expr.(*ast.IntLit); literal {
		return true
	}
	if _, named := expr.(*ast.Ident); !named {
		return false
	}
	value, ok := a.evalConstExpr(expr)
	return ok && value.Kind == ConstInt
}

func (f assertHypothesisFact) deps() map[string]bool { return f.fact.Deps }

// collectScopeRangeFacts yields a scope's range facts as unified hypothesis facts, in sorted name order.
// Sorting keeps the emitted hypothesis text (and thus the discharge cache key — brick 5) deterministic.
func collectScopeRangeFacts(sc *Scope) []hypothesisFact {
	if sc == nil || len(sc.rangeFacts) == 0 {
		return nil
	}
	names := make([]string, 0, len(sc.rangeFacts))
	for name := range sc.rangeFacts {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]hypothesisFact, 0, len(names))
	for _, name := range names {
		out = append(out, rangeHypothesisFact{name: name, r: sc.rangeFacts[name]})
	}
	return out
}

// collectScopeAssertFacts yields a scope's assert facts as unified hypothesis facts, in record order.
func collectScopeAssertFacts(sc *Scope) []hypothesisFact {
	if sc == nil || len(sc.smtAssertFacts) == 0 {
		return nil
	}
	out := make([]hypothesisFact, 0, len(sc.smtAssertFacts))
	for _, fact := range sc.smtAssertFacts {
		out = append(out, assertHypothesisFact{fact: fact})
	}
	return out
}

// renderHypothesisFacts walks the active scope chain (honoring the closed-world wall) and renders every
// fact produced by `collect` for each scope into one SMT hypothesis blob. This is the SINGLE rendering
// path both range-fact and assert-fact hypotheses now flow through. `dedupeByName` reproduces the
// range-fact shadowing rule (a closer scope's fact shadows an outer one) and must stay false for assert
// facts, which are emitted per-occurrence.
func (a *Analyzer) renderHypothesisFacts(tr *smtTranslator, collect func(*Scope) []hypothesisFact, dedupeByName bool) string {
	if a == nil || a.currentScope == nil || tr == nil {
		return ""
	}
	var b strings.Builder
	var seen map[string]bool
	if dedupeByName {
		seen = map[string]bool{}
	}
	for sc := a.currentScope; sc != nil; sc = sc.Parent {
		closedHere := sc.closedWorld
		for _, f := range collect(sc) {
			if !a.hypothesisFactBindingsCurrent(sc, f) {
				continue // a shadowing binding now owns one of the fact's names
			}
			if dedupeByName {
				if rf, ok := f.(rangeHypothesisFact); ok {
					if seen[rf.name] {
						continue // a closer scope's fact shadows an outer one
					}
					seen[rf.name] = true
				}
			}
			for _, line := range f.hypotheses(tr) {
				b.WriteString(line)
			}
		}
		if closedHere {
			break
		}
	}
	return b.String()
}

// factInvalidatedBy reports whether a fact's dependency roots intersect the mutated-root set. A fact with
// no identifiable roots is never invalidated here; conservative whole-clear is handled by callers.
func factInvalidatedBy(f hypothesisFact, mutationRoots map[string]bool) bool {
	d := f.deps()
	if len(d) == 0 {
		return false
	}
	return depsIntersect(d, mutationRoots)
}
