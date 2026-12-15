package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/astscan"
	"elisacore/src/exprpurity"
	"elisacore/src/lexer"
)

func whereRefinementTypeExpr(te ast.TypeExpr) (*ast.WhereRefinementTypeExpr, bool) {
	switch n := te.(type) {
	case *ast.WhereRefinementTypeExpr:
		return n, true
	case *ast.OwnedType:
		return whereRefinementTypeExpr(n.Elem)
	}
	return nil, false
}

// whereTypeForReassignTarget returns the declared where-refinement type of a plain-identifier
// local when (and only when) its DECLARED type is a WhereRefinementTypeExpr. It is a pure lookup
// over the symbol's originating VarDeclStmt AST: non-identifier targets, non-locals, and
// non-where-typed locals all yield (nil,"",false), so reassignment re-discharge is a no-op
// everywhere except where-typed locals. Added for assignment re-discharge (analyzer_flow.go) and
// deliberately does NOT touch any existing discharge function.
func (a *Analyzer) whereTypeForReassignTarget(target ast.Expr) (*ast.WhereRefinementTypeExpr, string, bool) {
	if a == nil || a.currentScope == nil {
		return nil, "", false
	}
	ident, ok := target.(*ast.Ident)
	if !ok {
		return nil, "", false
	}
	sym, ok := a.currentScope.Lookup(ident.Name)
	if !ok || sym == nil || sym.Kind != SymbolLocal {
		return nil, "", false
	}
	decl, ok := sym.Node.(*ast.VarDeclStmt)
	if !ok || decl == nil || decl.Type == nil {
		return nil, "", false
	}
	wt, ok := whereRefinementTypeExpr(decl.Type)
	if !ok || wt == nil || wt.Predicate == nil {
		return nil, "", false
	}
	return wt, ident.Name, true
}

func (a *Analyzer) analyzeParamWhereRefinements(fn *ast.FuncDecl) {
	if a == nil || fn == nil {
		return
	}
	params := a.readOnlyExpandedFuncDeclParams(fn)
	a.ghostReadAllowed++
	defer func() { a.ghostReadAllowed-- }()
	for i, param := range params {
		rt, ok := whereRefinementTypeExpr(param.Type)
		if !ok || rt == nil || rt.Predicate == nil {
			continue
		}
		a.validateWhereParamReferences(rt.Predicate, param.Name, params[:i])
		a.analyzeWhereBoolPredicate(rt.Predicate)
		a.seedRangeFactsFromCondition(rt.Predicate)
		a.collectBoundEqualitiesForCondition(rt.Predicate, true)
	}
}

func (a *Analyzer) analyzeReturnWhereRefinement(fn *ast.FuncDecl, fnType *FuncType) {
	if a == nil || fn == nil {
		return
	}
	rt, ok := whereRefinementTypeExpr(fn.ReturnType)
	if !ok || rt == nil || rt.Predicate == nil {
		return
	}
	saved := a.currentScope
	scope := NewScope(saved)
	if fnType != nil && fnType.Return != nil && !isVoidType(fnType.Return) {
		scope.Define(&Symbol{Name: "result", Kind: SymbolLocal, Type: fnType.Return})
	}
	a.currentScope = scope
	a.inEnsureContext = true
	a.ghostReadAllowed++
	defer func() {
		a.currentScope = saved
		a.inEnsureContext = false
		a.ghostReadAllowed--
	}()
	a.validateWhereResultReferences(rt.Predicate, fn.Params)
	a.analyzeWhereBoolPredicate(rt.Predicate)
}

func (a *Analyzer) dischargeReturnWhereRefinement(stmt *ast.ReturnStmt) {
	if a == nil || a.currentFuncDecl == nil || stmt == nil || stmt.Value == nil {
		return
	}
	rt, ok := whereRefinementTypeExpr(a.currentFuncDecl.ReturnType)
	if !ok || rt == nil || rt.Predicate == nil {
		return
	}
	subst := map[string]ast.Expr{"result": stmt.Value}
	a.dischargeWherePredicate(rt.Predicate, subst, stmt.Pos(), "return where refinement")
}

func (a *Analyzer) dischargeLocalWhereRefinement(stmt *ast.VarDeclStmt) {
	if a == nil || stmt == nil || stmt.Type == nil {
		return
	}
	rt, ok := whereRefinementTypeExpr(stmt.Type)
	if !ok || rt == nil || rt.Predicate == nil {
		return
	}
	a.ghostReadAllowed++
	a.validateWhereLocalReferences(rt.Predicate, stmt.Name)
	a.analyzeWhereBoolPredicate(rt.Predicate)
	a.ghostReadAllowed--
	// Route the discharge through dischargeWhereRefinement so all local binding-site
	// obligations use the shared prover ladder (linear → SMT → runtime).
	if !a.dischargeWhereRefinement(rt, stmt.Name, stmt.Value, stmt.Pos(), "local where refinement") {
		// Obligation unknown — record as runtime and emit the rich proof-lint diagnostic.
		a.recordProof(stmt.Pos(), "local where refinement", "where", ProofRuntime)
		subst := map[string]ast.Expr{}
		if stmt.Value != nil {
			subst[stmt.Name] = stmt.Value
		}
		diag := a.buildRequiresFailureDiagnostic(rt.Predicate, subst, "")
		a.proofLint(stmt.Pos(), "%s", diag.Format("local where refinement")+a.solverNote())
	}
	a.seedRangeFactsFromCondition(rt.Predicate)
	a.collectBoundEqualitiesForCondition(rt.Predicate, true)
}

func (a *Analyzer) checkCalleeParamWhereRefinements(call *ast.CallExpr, declName string, params []ast.ParamDecl, args []ast.Expr) {
	if a == nil || call == nil {
		return
	}
	var subst map[string]ast.Expr
	for i, param := range params {
		rt, ok := whereRefinementTypeExpr(param.Type)
		if !ok || rt == nil || rt.Predicate == nil {
			continue
		}
		if subst == nil {
			subst = make(map[string]ast.Expr, len(params))
			for j, p := range params {
				if j < len(args) && args[j] != nil {
					subst[p.Name] = args[j]
				}
			}
		}
		a.validateWhereParamReferences(rt.Predicate, param.Name, params[:i])
		a.dischargeWherePredicate(rt.Predicate, subst, call.Pos(), "where precondition of "+declName)
	}
}

func (a *Analyzer) dischargeWherePredicate(pred ast.Expr, subst map[string]ast.Expr, pos lexer.Pos, subject string) {
	if a.directCallReturnWhereEntails(pred, subst) {
		a.recordProof(pos, subject, "where", ProofProvenContract)
		return
	}
	switch a.proveRequiresClause(pred, subst) {
	case requiresProven:
		a.recordProof(pos, subject, "where", ProofProvenLinear)
	case requiresRefuted:
		a.recordProof(pos, subject, "where", ProofRefuted)
		a.errorf(pos, "%s is violated", subject)
	default:
		proven, counterexample := a.trySMTProveRequires(pred, subst)
		if proven {
			a.recordProof(pos, subject, "where", ProofProvenSMT)
			return
		}
		a.recordProof(pos, subject, "where", ProofRuntime)
		diag := a.buildRequiresFailureDiagnostic(pred, subst, counterexample)
		a.proofLint(pos, "%s", diag.Format(subject)+a.solverNote())
	}
}

// Transport the callee's postcondition through the exact call being checked.
// Call arguments are in parameter order only after named/default argument resolution.
func (a *Analyzer) directCallReturnWhereEntails(pred ast.Expr, subst map[string]ast.Expr) bool {
	if a == nil || pred == nil || len(subst) == 0 {
		return false
	}
	var call *ast.CallExpr
	for _, value := range subst {
		if candidate, ok := unwrapParen(value).(*ast.CallExpr); ok {
			if call != nil {
				return false
			}
			call = candidate
		}
	}
	if call == nil {
		return false
	}
	decl, ok := a.resolveDirectCallFuncDecl(call)
	if !ok || decl == nil {
		return false
	}
	ret, ok := whereRefinementTypeExpr(decl.ReturnType)
	if !ok || ret == nil || ret.Predicate == nil {
		return false
	}
	args := call.Args
	if call.ResolvedArgsValid && call.ResolvedCommonArgs == nil {
		args = call.ResolvedArgs
	} else if call.NamedArgCount() != 0 || call.HasArgForward {
		return false
	}
	if len(args) != len(decl.Params) {
		return false
	}
	bindings := map[string]ast.Expr{"result": call}
	for i, param := range decl.Params {
		if args[i] == nil || a.paramIsMutable(param) {
			return false
		}
		bindings[param.Name] = args[i]
	}
	want := substituteIdents(pred, subst)
	have := substituteIdents(ret.Predicate, bindings)
	if a.whereBoundsEntail(have, want, call) {
		return true
	}
	// Preserve exact forwarding of other predicate forms for a single result.
	if len(subst) != 1 {
		return false
	}
	key := optimizationExprString(stripOptimizationParens(want))
	return key != "" && key == optimizationExprString(stripOptimizationParens(have))
}

// Every requested conjunct needs evidence. One stronger conjunct suffices for
// each bound. Never split disjunctions or identify two separate call evaluations.
func (a *Analyzer) whereBoundsEntail(have, want ast.Expr, call *ast.CallExpr) bool {
	goal, ok := unwrapParen(want).(*ast.BinaryExpr)
	if !ok || goal.LoweredCall != nil {
		return false
	}
	if goal.Op == lexer.TOKEN_AND {
		return a.whereBoundsEntail(have, goal.Left, call) && a.whereBoundsEntail(have, goal.Right, call)
	}
	fact, ok := unwrapParen(have).(*ast.BinaryExpr)
	if !ok || fact.LoweredCall != nil {
		return false
	}
	if fact.Op == lexer.TOKEN_AND {
		return a.whereBoundsEntail(fact.Left, want, call) || a.whereBoundsEntail(fact.Right, want, call)
	}
	from, left := whereCallBound(fact, call)
	to, right := whereCallBound(goal, call)
	if left == nil || right == nil {
		return false
	}
	// Compose the producer's inequality with an independently proven
	// relation between immutable caller bounds. A strict goal needs at
	// least one strict edge. Equality permits either direction.
	relation := to
	switch to {
	case lexer.TOKEN_LT, lexer.TOKEN_LTEQ:
		switch from {
		case lexer.TOKEN_LT:
			relation = lexer.TOKEN_LTEQ
		case lexer.TOKEN_LTEQ, lexer.TOKEN_EQEQ:
		default:
			return false
		}
	case lexer.TOKEN_GT, lexer.TOKEN_GTEQ:
		switch from {
		case lexer.TOKEN_GT:
			relation = lexer.TOKEN_GTEQ
		case lexer.TOKEN_GTEQ, lexer.TOKEN_EQEQ:
		default:
			return false
		}
	case lexer.TOKEN_EQEQ:
		if from != to {
			return false
		}
	default:
		return false
	}
	if literal, ok := left.(*ast.IntLit); ok {
		other, ok := right.(*ast.IntLit)
		return relation != lexer.TOKEN_LT && relation != lexer.TOKEN_GT && ok && literal.Value == other.Value && literal.Suffix == other.Suffix && literal.IsHex == other.IsHex
	}
	if a.currentScope == nil {
		return false
	}
	name, ok := immutableIntIdentName(a, a.currentScope, left)
	other, valid := immutableIntIdentName(a, a.currentScope, right)
	if !ok || !valid {
		return false
	}
	if name == other {
		return relation != lexer.TOKEN_LT && relation != lexer.TOKEN_GT
	}
	if relation == lexer.TOKEN_GT || relation == lexer.TOKEN_GTEQ {
		name, other = other, name
		relation = flipComparison(relation)
	}
	return a.relationalProofForNames(name, other, relation) == requiresProven
}

func whereCallBound(comparison *ast.BinaryExpr, call *ast.CallExpr) (lexer.TokenKind, ast.Expr) {
	switch comparison.Op {
	case lexer.TOKEN_LT, lexer.TOKEN_LTEQ, lexer.TOKEN_GT, lexer.TOKEN_GTEQ, lexer.TOKEN_EQEQ:
		if unwrapParen(comparison.Left) == call {
			return comparison.Op, unwrapParen(comparison.Right)
		}
		if unwrapParen(comparison.Right) == call {
			return flipComparison(comparison.Op), unwrapParen(comparison.Left)
		}
	}
	return comparison.Op, nil
}

func (a *Analyzer) analyzeWhereBoolPredicate(pred ast.Expr) {
	if pred == nil {
		return
	}
	if !wherePredicateIsSideEffectFree(pred) {
		a.errorf(pred.Pos(), "where refinement predicate must be pure and side-effect-free")
	}
	t := a.analyzeExpr(pred)
	if t != nil && !IsBoolType(t) {
		a.errorf(pred.Pos(), "where refinement predicate must be bool, got %s", typeString(t))
	}
}

func (a *Analyzer) validateWhereParamReferences(pred ast.Expr, self string, earlier []ast.ParamDecl) {
	allowed := map[string]bool{self: true}
	for _, p := range earlier {
		allowed[p.Name] = true
	}
	a.validateWhereReferences(pred, allowed, "parameter where refinement may only reference its parameter and earlier parameters")
}

func (a *Analyzer) validateWhereResultReferences(pred ast.Expr, params []ast.ParamDecl) {
	allowed := map[string]bool{"result": true}
	for _, p := range params {
		allowed[p.Name] = true
	}
	a.validateWhereReferences(pred, allowed, "return where refinement may only reference result and parameters")
}

func (a *Analyzer) validateWhereLocalReferences(pred ast.Expr, self string) {
	allowed := map[string]bool{self: true}
	for _, name := range exprIdentNames(pred) {
		if allowed[name] {
			continue
		}
		if a.currentScope != nil {
			if _, ok := a.currentScope.Lookup(name); ok {
				allowed[name] = true
			}
		}
	}
	a.validateWhereReferences(pred, allowed, "local where refinement may only reference the local and values in scope")
}

func (a *Analyzer) validateWhereReferences(pred ast.Expr, allowed map[string]bool, msg string) {
	for _, name := range exprIdentNames(pred) {
		if allowed[name] || name == "true" || name == "false" {
			continue
		}
		if a != nil {
			if _, ok := a.namedTypes[name]; ok {
				continue
			}
		}
		if allowed[name] {
			continue
		}
		a.errorf(pred.Pos(), "%s: %q is not available here", msg, name)
	}
}

// wherePredicateIsSideEffectFree reports whether expr is observably side-effect-free and therefore
// safe to use as a where-refinement predicate. The analysis is CONSERVATIVE: only node kinds whose
// semantics are definitively pure return true; every unknown kind returns false (sound over-rejection
// rather than unsound under-rejection). CallExpr is intentionally NOT listed — a general call can
// run arbitrary code and must not be classified as pure.
func wherePredicateIsSideEffectFree(expr ast.Expr) bool { return exprpurity.WherePredicate(expr) }

func exprIdentNames(expr ast.Expr) []string                 { return astscan.ExprIdentNames(expr) }
func visitExprIdentNames(expr ast.Expr, visit func(string)) { astscan.VisitExprIdentNames(expr, visit) }

// seedWhereRefinementFact records the where predicate of a local binding as an SMT assert-fact so
// later obligations in the same scope can consume it. Only fires when the declared type is a
// WhereRefinementTypeExpr; no-ops otherwise, so non-where locals are unaffected.
//
// The predicate is recorded as-is: it already references the bound name (e.g. `x > 0` for
// `x: i64 where x > 0`), so smtFactDeps will include `x` and invalidateSMTAssertFactsForTarget will
// drop the fact the moment `x` is mutated — precisely the invalidation-on-mutation behaviour required.
// An immutable local is never mutated, so the fact lives for the binding's whole scope.
func (a *Analyzer) seedWhereRefinementFact(n *ast.VarDeclStmt) {
	if a == nil || n == nil || a.currentScope == nil {
		return
	}
	wt, ok := n.Type.(*ast.WhereRefinementTypeExpr)
	if !ok || wt == nil || wt.Predicate == nil {
		return
	}
	// Record the predicate as an SMT assert-fact. The predicate already carries the bound variable's
	// name as an identifier; smtFactDeps extracts it as a dependency root, and
	// invalidateSMTAssertFactsForTarget drops the fact when that root is mutated.
	a.recordSMTAssertFact(wt.Predicate)
}

// seedParamWhereRefinementFacts records the where-predicate of each immutable param as an SMT
// assert-fact on function entry. This is the param-boundary analogue of seedWhereRefinementFact for
// locals: parameters declared as `p: T where P(p)` are assumed to satisfy P on entry (the CALLER is
// responsible for the discharge at the call site), so the body may use P as a proven hypothesis.
//
// Mutable params are skipped: a mutation of `p` inside the body would invalidate the fact, but we
// must not confuse "invalidated by body mutation" with "the fact was never true". Skipping is always
// sound (just means the body re-proves P via SMT if needed), and matches the conservatism of
// seedParamRefinementFacts for the range-fact channel.
func (a *Analyzer) seedParamWhereRefinementFacts(params []ast.ParamDecl) {
	if a == nil || a.currentScope == nil {
		return
	}
	for _, param := range params {
		if a.paramIsMutable(param) {
			continue
		}
		wt, ok := param.Type.(*ast.WhereRefinementTypeExpr)
		if !ok || wt == nil || wt.Predicate == nil {
			continue
		}
		a.recordSMTAssertFact(wt.Predicate)
	}
}

// dischargeWhereRefinement checks that the value assigned to a where-typed local binding satisfies
// the where predicate at the binding site. It routes through the shared proof ladder
// (proveRequiresClause → trySMTProveRequires) rather than a parallel discharge path, so where
// behaves like requires/ensure/is Law at the proof engine level.
//
// pos and subject are used for diagnostics and proof recording. When initExpr is nil (no
// initializer), a no-op substitution is used and the obligation is still attempted.
//
// The predicate is substituted: `x: i64 where P` at `x = expr` becomes `P[x ↦ expr]` as the goal.
// Substitution is performed via the standard proveRequiresClause substitution map so the prover
// never sees the binding name — only the initializer expression.
//
// Returns true when the obligation was statically discharged (proved or refuted — refuted also emits
// an error). Returns false when the obligation is unknown and a runtime check is warranted.
func (a *Analyzer) dischargeWhereRefinement(wt *ast.WhereRefinementTypeExpr, bindingName string, initExpr ast.Expr, pos lexer.Pos, subject string) bool {
	if a == nil || wt == nil || wt.Predicate == nil {
		return true // nothing to prove
	}
	// Build a substitution: replace the binding name with the initializer expression so the
	// predicate becomes a pure constraint over the initializer values. This is the same
	// substitution that proveRequiresClause uses for `requires` clauses at call sites.
	subst := map[string]ast.Expr{}
	if initExpr != nil {
		subst[bindingName] = initExpr
	}
	if a.directCallReturnWhereEntails(wt.Predicate, subst) {
		a.recordProof(pos, subject, "where", ProofProvenContract)
		return true
	}
	// Tier 1: linear clause prover (interval arithmetic over known ranges / written-const facts).
	switch a.proveRequiresClause(wt.Predicate, subst) {
	case requiresProven:
		a.recordProof(pos, subject, "where", ProofProvenLinear)
		return true
	case requiresRefuted:
		// Statically refuted — emit a hard error; do not fall through to a runtime check.
		a.recordProof(pos, subject, "where", ProofRefuted)
		a.errorf(pos, "%s is violated", subject)
		return true
	}
	// Tier 2: SMT solver (Z3 via SMT-LIB2 subprocess, only when -smt is active).
	if proven, _ := a.trySMTProveRequires(wt.Predicate, subst); proven {
		a.recordProof(pos, subject, "where", ProofProvenSMT)
		return true
	}
	// Unknown — caller should emit a runtime check diagnostic.
	return false
}
