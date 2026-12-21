package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// Sequential loop-body model: a fallback for the invariant and termination provers when the
// simultaneous-substitution capture (captureLoopBodyEffectMode) and its guard-`if` path enumeration
// decline. It symbolically executes the body statement by statement:
//
//   - an immutable body-local `name: T = v` binds name to v composed with the state so far (a let);
//   - `x <- v` on a scalar local/param rebinds x to v composed with the state so far, so later reads
//     (and later writes to x) see the sequential value, expressed over the iteration's PRE-state;
//   - an `if`/`elif`/`else` forks the path; each guard is composed with the state at the `if`, so a
//     guard reading a let or an earlier write means its value at that point, never the pre-state;
//   - `break`/`return` end the path as exiting.
//
// Every expression it admits is effect-free except for calls to resolved functions with no mutable
// or linear reference parameter: such a callee cannot write any body local or parameter, so the
// model's state is exact. An element store is passed over when nothing the proof reads can see it
// (seqLoopStoreLeavesSpecs). Anything else (other stores, method calls, address-of, nested loops,
// mutable lets, writes to reference-typed or non-local roots) declines the whole model.

const (
	seqLoopMaxPaths = 16
	seqLoopMaxDepth = 6
)

type seqLoopFrag struct {
	conds  []ast.Expr
	state  map[string]ast.Expr // assigned scalars, over the pre-state
	lets   map[string]ast.Expr // body-local immutable bindings, over the pre-state
	exited bool
	// continued marks a path that reached `continue`: it returns to the loop head with its state
	// (after the range loop's increment, applied at the `continue`), so later statements skip it.
	continued bool
}

func (f seqLoopFrag) done() bool { return f.exited || f.continued }

func (f seqLoopFrag) clone() seqLoopFrag {
	out := seqLoopFrag{conds: append([]ast.Expr{}, f.conds...), state: map[string]ast.Expr{}, lets: map[string]ast.Expr{}, exited: f.exited, continued: f.continued}
	for k, v := range f.state {
		out.state[k] = v
	}
	for k, v := range f.lets {
		out.lets[k] = v
	}
	return out
}

func (f seqLoopFrag) env() map[string]ast.Expr {
	env := make(map[string]ast.Expr, len(f.state)+len(f.lets))
	for k, v := range f.state {
		env[k] = v
	}
	for k, v := range f.lets {
		env[k] = v
	}
	return env
}

// sequentialLoopBodyPaths returns the body's paths with composed guards and net substitutions.
func (a *Analyzer) sequentialLoopBodyPaths(body []ast.Stmt) ([]loopBodyPath, bool) {
	if a == nil || a.currentScope == nil {
		return nil, false
	}
	stmts := stripLeadingContracts(body)
	if len(stmts) == 0 {
		return nil, false
	}
	frags, ok := a.seqLoopWalk(stmts, []seqLoopFrag{{state: map[string]ast.Expr{}, lets: map[string]ast.Expr{}}}, 0)
	if !ok || len(frags) == 0 || len(frags) > seqLoopMaxPaths {
		return nil, false
	}
	out := make([]loopBodyPath, 0, len(frags))
	for _, f := range frags {
		path := loopBodyPath{conds: f.conds, exits: f.exited}
		if !f.exited {
			path.subst = f.state
		}
		out = append(out, path)
	}
	return out, true
}

func (a *Analyzer) seqLoopWalk(stmts []ast.Stmt, frontier []seqLoopFrag, depth int) ([]seqLoopFrag, bool) {
	if depth > seqLoopMaxDepth {
		return nil, false
	}
	for _, s := range inlinePermissionBlocks(stmts) {
		if len(frontier) > seqLoopMaxPaths {
			return nil, false
		}
		switch n := s.(type) {
		case *ast.VarDeclStmt:
			if n == nil || n.Mutable || n.Ghost || n.Value == nil || n.Name == "" {
				return nil, false
			}
			if _, bound := a.currentScope.Lookup(n.Name); bound {
				return nil, false // a let shadowing a visible name would change what later reads mean
			}
			if !a.seqLoopValueAdmissible(n.Value) {
				return nil, false
			}
			for i := range frontier {
				if frontier[i].done() {
					continue
				}
				if _, again := frontier[i].lets[n.Name]; again {
					return nil, false
				}
				v, ok := substituteLemmaEnsure(n.Value, frontier[i].env())
				if !ok {
					return nil, false
				}
				frontier[i].lets[n.Name] = v
				// A path that continues past the read was in bounds: every element read is proven
				// in bounds or checked at run time.
				if bound, ok := a.seqLoopReadBound(n.Value, v); ok {
					frontier[i].conds = append(frontier[i].conds, bound)
				}
			}
		case *ast.AssignStmt:
			if a.seqLoopStoreLeavesSpecs(n) {
				continue
			}
			target, ok := n.Target.(*ast.Ident)
			if !ok || target == nil || n.Value == nil || !a.seqLoopWritableRoot(target.Name) {
				return nil, false
			}
			if n.Optional {
				return nil, false
			}
			if !a.seqLoopValueAdmissible(n.Value) {
				return nil, false
			}
			for i := range frontier {
				if frontier[i].done() {
					continue
				}
				if _, isLet := frontier[i].lets[target.Name]; isLet {
					return nil, false
				}
				v, ok := substituteLemmaEnsure(n.Value, frontier[i].env())
				if !ok {
					return nil, false
				}
				frontier[i].state[target.Name] = v
			}
		case *ast.IfStmt:
			if n == nil || n.Cond == nil {
				return nil, false
			}
			type arm struct {
				cond ast.Expr
				body []ast.Stmt
			}
			arms := []arm{{n.Cond, n.Then}}
			for _, e := range n.Elifs {
				if e.Cond == nil {
					return nil, false
				}
				arms = append(arms, arm{e.Cond, e.Body})
			}
			for _, arm := range arms {
				if !a.seqLoopValueAdmissible(arm.cond) {
					return nil, false
				}
			}
			var next []seqLoopFrag
			for _, f := range frontier {
				if f.done() {
					next = append(next, f)
					continue
				}
				env := f.env()
				var negated []ast.Expr
				for _, arm := range arms {
					cond, ok := substituteLemmaEnsure(arm.cond, env)
					if !ok {
						return nil, false
					}
					taken := f.clone()
					taken.conds = append(taken.conds, negated...)
					taken.conds = append(taken.conds, cond)
					sub, ok := a.seqLoopWalkArm(arm.body, taken, depth+1)
					if !ok {
						return nil, false
					}
					next = append(next, sub...)
					negated = append(negated, &ast.UnaryExpr{Position: cond.Pos(), Op: lexer.TOKEN_NOT, Operand: &ast.ParenExpr{Position: cond.Pos(), Inner: cond}})
				}
				rest := f.clone()
				rest.conds = append(rest.conds, negated...)
				sub, ok := a.seqLoopWalkArm(n.Else, rest, depth+1)
				if !ok {
					return nil, false
				}
				next = append(next, sub...)
				if len(next) > seqLoopMaxPaths {
					return nil, false
				}
			}
			frontier = next
		case *ast.BreakStmt, *ast.ReturnStmt:
			for i := range frontier {
				if !frontier[i].continued {
					frontier[i].exited = true
				}
			}
		case *ast.ContinueStmt:
			for i := range frontier {
				if frontier[i].done() {
					continue
				}
				// A range loop increments its index on `continue`; the synthesized while body only
				// increments at its end, so apply the step here over this path's state.
				for name, step := range a.seqLoopContinueStep {
					v, ok := substituteLemmaEnsure(step, frontier[i].env())
					if !ok {
						return nil, false
					}
					frontier[i].state[name] = v
				}
				frontier[i].continued = true
			}
		case *ast.ExprStmt:
			// An assert changes no tracked state: it passes or aborts. Beyond ghost calls, its
			// condition may call functions whose only possible effect is to abort.
			if !a.loopBodyAssertIsPure(n) {
				cond, isAssert := a.assertedCondition(n.Expr)
				if !isAssert || !a.seqLoopAssertAdmissible(cond) || !a.callsAreStateIndependent(cond) {
					return nil, false
				}
			}
			// Body-local immutable names are tracked per path. A local named `assert` or `ASSERT`
			// shadows the builtin on that path even though it is not in the enclosing scope used by
			// assertedCondition; decline rather than misclassifying a user call as a proof-only check.
			for _, frag := range frontier {
				if _, shadowed := frag.lets["assert"]; shadowed {
					return nil, false
				}
				if _, shadowed := frag.lets["ASSERT"]; shadowed {
					return nil, false
				}
			}
		case *ast.PassStmt:
		default:
			return nil, false
		}
	}
	return frontier, true
}

// seqLoopWalkArm walks one branch of an `if`. A branch that runs straight-line statements
// and then leaves through `return` or `break` never reaches the next loop head, so its
// statements cannot affect whether an invariant is preserved; it becomes an exited path
// without being modeled (its locals and asserts may use forms the model does not admit).
func (a *Analyzer) seqLoopWalkArm(body []ast.Stmt, frag seqLoopFrag, depth int) ([]seqLoopFrag, bool) {
	if seqLoopStraightExit(body) {
		frag.exited = true
		return []seqLoopFrag{frag}, true
	}
	return a.seqLoopWalk(body, []seqLoopFrag{frag}, depth)
}

func seqLoopStraightExit(body []ast.Stmt) bool {
	if len(body) == 0 {
		return false
	}
	switch body[len(body)-1].(type) {
	case *ast.ReturnStmt, *ast.BreakStmt:
	default:
		return false
	}
	for _, stmt := range body[:len(body)-1] {
		switch stmt.(type) {
		case *ast.VarDeclStmt, *ast.ExprStmt, *ast.AssignStmt, *ast.PassStmt:
		default:
			return false
		}
	}
	return true
}

// seqLoopWritableRoot admits a write target the model tracks exactly: a mutable, non-reference
// local or parameter, which no admitted callee can reach.
func (a *Analyzer) seqLoopWritableRoot(name string) bool {
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym == nil || sym.Type == nil {
		return false
	}
	if sym.Kind != SymbolLocal && sym.Kind != SymbolParam {
		return false
	}
	if _, isRef := StripAggregateStateType(sym.Type).(*RefType); isRef {
		return false
	}
	return (IsNumericType(sym.Type) && !IsFloatType(sym.Type)) || IsBoolType(sym.Type)
}

// seqLoopValueAdmissible admits reads, arithmetic, slices, casts and calls to resolved free
// functions none of whose parameters is a mutable or linear reference.
func (a *Analyzer) seqLoopValueAdmissible(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.IntLit, *ast.FloatLit, *ast.BoolLit, *ast.StringLit, *ast.CharLit:
		return true
	case *ast.Ident:
		return n != nil && !a.seqLoopNameIsMutableGlobal(n.Name)
	case *ast.ParenExpr:
		return n != nil && a.seqLoopValueAdmissible(n.Inner)
	case *ast.FieldExpr:
		return n != nil && !n.Safe && a.seqLoopValueAdmissible(n.Object)
	case *ast.IndexExpr:
		return n != nil && n.Index2 == nil && n.Fallback == nil && !n.LegacyElseFallback &&
			n.AsSpecialize == nil && n.AsOverlayCall == nil &&
			a.seqLoopValueAdmissible(n.Object) && a.seqLoopValueAdmissible(n.Index)
	case *ast.SliceExpr:
		return n != nil && a.seqLoopValueAdmissible(n.Object) &&
			(n.Start == nil || a.seqLoopValueAdmissible(n.Start)) &&
			(n.End == nil || a.seqLoopValueAdmissible(n.End))
	case *ast.UnaryExpr:
		return n != nil && n.Op != lexer.TOKEN_AMPERSAND && a.seqLoopValueAdmissible(n.Operand)
	case *ast.BinaryExpr:
		return n != nil && a.seqLoopValueAdmissible(n.Left) && a.seqLoopValueAdmissible(n.Right)
	case *ast.CastExpr:
		return n != nil && isPureNumericValueCast(n) && a.seqLoopValueAdmissible(n.Operand)
	case *ast.TernaryExpr:
		return n != nil && a.seqLoopValueAdmissible(n.Cond) && a.seqLoopValueAdmissible(n.Value) && a.seqLoopValueAdmissible(n.Alt)
	case *ast.CallExpr:
		if n == nil {
			return false
		}
		if _, ok := n.Func.(*ast.Ident); !ok {
			return false
		}
		decl, ok := a.resolveDirectCallFuncDecl(n)
		if !ok || decl == nil {
			return false
		}
		sym, ok := a.symbolForFuncDecl(decl)
		if !ok || sym == nil {
			return false
		}
		fnType, ok := sym.Type.(*FuncType)
		if !ok || fnType == nil || len(fnType.Params) != len(n.Args) {
			return false
		}
		for _, p := range fnType.Params {
			if ref, isRef := StripAggregateStateType(p).(*RefType); isRef && (ref.Mutable || ref.Linear) {
				return false
			}
		}
		for _, arg := range n.Args {
			if !a.seqLoopValueAdmissible(arg) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// seqLoopAssertAdmissible extends seqLoopValueAdmissible with quantifiers, including a runtime
// range quantifier the parser lowered to a flag-and-loop block. An assert condition is only
// checked, never substituted into the path state, so bound variables need no capture-avoiding
// substitution; the quantifier's range and predicate must still be admissible reads.
func (a *Analyzer) seqLoopAssertAdmissible(expr ast.Expr) bool {
	switch n := expr.(type) {
	case *ast.QuantifierExpr:
		return n != nil && n.Body != nil && (n.In == nil || a.seqLoopAssertAdmissible(n.In)) && a.seqLoopAssertAdmissible(n.Body)
	case *ast.ExprBlock:
		loop, predicate, _, ok := runtimeRangeQuantifierParts(n)
		return ok && a.seqLoopAssertAdmissible(loop.Start) && a.seqLoopAssertAdmissible(loop.End) && a.seqLoopAssertAdmissible(predicate)
	case *ast.ParenExpr:
		return n != nil && a.seqLoopAssertAdmissible(n.Inner)
	case *ast.UnaryExpr:
		return n != nil && n.Op != lexer.TOKEN_AMPERSAND && a.seqLoopAssertAdmissible(n.Operand)
	case *ast.BinaryExpr:
		return n != nil && a.seqLoopAssertAdmissible(n.Left) && a.seqLoopAssertAdmissible(n.Right)
	case *ast.TernaryExpr:
		return n != nil && a.seqLoopAssertAdmissible(n.Cond) && a.seqLoopAssertAdmissible(n.Value) && a.seqLoopAssertAdmissible(n.Alt)
	default:
		return a.seqLoopValueAdmissible(expr)
	}
}

// typeSequentialPathsQuietly types the composed (pre-state) guard and update expressions on the
// pre-loop scope so the SMT translator sees their widths; diagnostics and proof records of this
// typing pass are discarded.
func (a *Analyzer) typeSequentialPathsQuietly(paths []loopBodyPath) {
	proofProbe := a.beginProofReportProbe()
	defer proofProbe.restore()
	savedSuppress := a.suppressDiagnostics
	a.suppressDiagnostics = true
	a.ghostReadAllowed++
	defer func() {
		a.suppressDiagnostics = savedSuppress
		a.ghostReadAllowed--
	}()
	for _, p := range paths {
		for _, c := range p.conds {
			if a.exprType(c) == nil {
				a.analyzeCondExpr(c)
			}
		}
		for _, v := range p.subst {
			if a.exprType(v) == nil {
				a.analyzeExpr(v)
			}
		}
	}
}

// seqLoopNameIsMutableGlobal reports a name bound to global storage, which an admitted callee may
// write; the model would read such a name as unchanged across the call.
func (a *Analyzer) seqLoopNameIsMutableGlobal(name string) bool {
	sym, ok := a.currentScope.Lookup(name)
	if !ok || sym == nil {
		return false
	}
	return sym.Kind == SymbolGlobal || sym.Kind == SymbolExternVar
}

// seqLoopSpecsReadNoGlobals checks the loop's guard and clauses for global-storage reads.
func (a *Analyzer) seqLoopSpecsReadNoGlobals(exprs ...ast.Expr) bool {
	names := map[string]bool{}
	for _, e := range exprs {
		if e != nil {
			collectExprIdentNames(e, names)
		}
	}
	for name := range names {
		if a.seqLoopNameIsMutableGlobal(name) {
			return false
		}
	}
	return true
}

// callsAreStateIndependent reports whether every call in expr is a direct call whose result
// depends only on its arguments and whose only possible effect is to abort.
func (a *Analyzer) callsAreStateIndependent(expr ast.Expr) bool {
	ok := true
	walkPruned(expr, func(node any) bool {
		if !ok {
			return false
		}
		if call, isCall := node.(*ast.CallExpr); isCall && call != nil {
			decl, direct := a.resolveDirectCallFuncDecl(call)
			if !direct || decl == nil || !a.callResultStateIndependent(a.readDecl(decl)) {
				ok = false
				return false
			}
		}
		return true
	})
	return ok
}

// seqLoopReadBound returns `index < container.count` over the pre-state for a binding whose value
// is a plain element read of a dynamic array.
func (a *Analyzer) seqLoopReadBound(value, preState ast.Expr) (ast.Expr, bool) {
	read, ok := stripOptimizationParens(value).(*ast.IndexExpr)
	if !ok || read == nil || read.Index2 != nil || read.Fallback != nil || read.LegacyElseFallback ||
		read.AsSpecialize != nil || read.AsOverlayCall != nil || read.AsBuiltinDictGet != nil {
		return nil, false
	}
	t := a.containerArgType(read.Object)
	if t == nil {
		t = a.newSMTTranslator(nil).placeStaticType(read.Object)
	}
	if t == nil || !isDArrayTypeMaybeRef(t) {
		return nil, false
	}
	pre, ok := stripOptimizationParens(preState).(*ast.IndexExpr)
	if !ok || pre == nil {
		return nil, false
	}
	pos := read.Pos()
	count := &ast.FieldExpr{Position: pos, Object: pre.Object, Field: "count"}
	return &ast.BinaryExpr{Position: pos, Op: lexer.TOKEN_LT, Left: pre.Index, Right: count}, true
}

// inlinePermissionBlocks splices the body of each handler-free `can P:` block into the statement
// list. Such a block only grants permissions to its statements; it changes no state itself. A
// block that declares a local keeps its scope and stays a block (inlining could let the local
// shadow a later read of an outer name).
func inlinePermissionBlocks(stmts []ast.Stmt) []ast.Stmt {
	var out []ast.Stmt
	for i, s := range stmts {
		block, ok := s.(*ast.CanStmt)
		if !ok || !permissionOnlyBlock(block) {
			if out != nil {
				out = append(out, s)
			}
			continue
		}
		if out == nil {
			out = append(make([]ast.Stmt, 0, len(stmts)+len(block.Body)), stmts[:i]...)
		}
		out = append(out, inlinePermissionBlocks(block.Body)...)
	}
	if out == nil {
		return stmts
	}
	return out
}

func permissionOnlyBlock(block *ast.CanStmt) bool {
	if block == nil || block.HandlerName != "" || len(block.HandlerArgs) != 0 || block.As != "" || len(block.Permissions) == 0 {
		return false
	}
	for _, s := range block.Body {
		if _, declares := s.(*ast.VarDeclStmt); declares {
			return false
		}
	}
	return true
}
