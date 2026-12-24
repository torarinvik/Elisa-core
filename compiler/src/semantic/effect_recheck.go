package semantic

import (
	"fmt"
	"os"
	"reflect"
	"slices"

	"elisacore/src/ast"
)

// recheckFunctionEffects analyzes the bodies again that rested on effects which were not
// the final ones, now with the effects of the whole program. Otherwise the answer would
// depend on the order of declarations, on the number of workers and, in a retained update,
// on what was edited. Three kinds of bodies are concerned: those that noted other effects
// (effect_reads.go), those that pass on a function, whose type then carries its effects,
// and those that called one through a copy of its type.
//
// It runs between the last body and the phases after the bodies. It leaves every row as
// the bodies left it, because the effect inference starts from there.
func (a *Analyzer) recheckFunctionEffects(decls []scopedDecl) {
	functions := permissionFunctionDecls(decls)
	index := newFunctionValueIndex(a, functions)
	users := index.users(decls)
	bodyRows := map[*FuncType]permissionRowSnapshot{}
	for row := range index.declared {
		bodyRows[row] = snapshotPermissionRow(row)
	}
	r := a.retained
	updating := r != nil && r.rbUpdating
	if updating {
		r.perms.restoreInitialRows(a, functions)
	}
	saved := a.permissionEffectsOutcome
	a.solveFunctionPermissionEffects(functions, len(functions)+4)
	a.permissionEffectsOutcome = saved
	inferred := map[*FuncType]permissionRowSnapshot{}
	for row := range index.declared {
		inferred[row] = snapshotPermissionRow(row)
	}
	replay := &bodyReplay{decls: decls, start: a.bodyDiagnosticsStart}
	var again []functionValueUser
	for _, user := range users {
		if index.answerMayDiffer(user, updating) {
			again = append(again, user)
		}
	}
	if len(again) != 0 {
		a.forgetEffectAnswers()
		repeated := make([]scopedDecl, len(again))
		for i, user := range again {
			repeated[i] = user.scoped
		}
		replay.forgetDiagnostics(a, repeated)
	}
	if postTiming {
		fmt.Fprintf(os.Stderr, "[post-timing] %d of %d declarations rested on other effects\n", len(again), len(users))
	}
	for _, user := range again {
		replay.analyzeAgain(a, user.scoped)
		for _, fn := range bodyFunctions(user.scoped.Decl) {
			if row := permissionDeclType(a, scopedDecl{Decl: fn}); row != nil {
				inferred[row].restore(row)
			}
		}
	}
	for row, before := range bodyRows {
		before.restore(row)
	}
}

// functionValueUser is a declaration with the functions it mentions as values.
type functionValueUser struct {
	scoped scopedDecl
	values []*FuncType // passed on, assigned or returned
	copies []*FuncType // called through a copy of their type, which keeps the effects it was made with
}

// answerMayDiffer reports whether user has to be analyzed again, now that the rows hold
// the effects of the whole program. In an update, an unedited user was analyzed with the
// rows that the program had before, so only what changed since then matters to it.
func (index *functionValueIndex) answerMayDiffer(user functionValueUser, updating bool) bool {
	a := index.analyzer
	switch user.scoped.Decl.(type) {
	case *ast.ConstDecl, *ast.GlobalDecl:
		if index.sawOtherEffects(nil) {
			return true
		}
	default:
		for _, fn := range bodyFunctions(user.scoped.Decl) {
			if index.sawOtherEffects(fn) {
				return true
			}
		}
	}
	var before map[*FuncType]permissionRowSnapshot
	if updating {
		perms := &a.retained.perms
		before = perms.rows
		for _, fn := range bodyFunctions(user.scoped.Decl) {
			if perms.bodyEdited[fn] || perms.summaryReanalyzed[fn] {
				before = nil
			}
		}
	}
	for _, row := range user.values {
		if last, known := before[row]; known && sameStringSlice(last.families, row.Permissions) {
			continue
		}
		if !sameStringSlice(row.Permissions, row.DeclaredPermissions) {
			return true
		}
		if _, known := before[row]; known {
			return true
		}
	}
	for _, row := range user.copies {
		if last, known := before[row]; known && !last.coveredBy(row) {
			return true
		}
	}
	return false
}

// functionValueIndex resolves the functions that analyzed syntax mentions. The type that
// the analysis recorded decides, so a local or a field of the same name does not count and
// an alias does; an expression without a recorded type counts by its spelling.
type functionValueIndex struct {
	analyzer *Analyzer
	declared map[*FuncType]bool
	named    map[string][]*FuncType
	spelled  map[string][]*FuncType
}

func newFunctionValueIndex(a *Analyzer, functions []scopedDecl) *functionValueIndex {
	index := &functionValueIndex{analyzer: a, declared: map[*FuncType]bool{}, named: map[string][]*FuncType{}, spelled: map[string][]*FuncType{}}
	for _, scoped := range functions {
		row := permissionDeclType(a, scoped)
		if row == nil {
			continue
		}
		index.declared[row] = true
		index.named[row.Name] = append(index.named[row.Name], row)
		segment := lastNameSegment(scoped.Decl.(*ast.FuncDecl).Name)
		index.spelled[segment] = append(index.spelled[segment], row)
	}
	return index
}

// users lists the declarations in source order, with the functions that each mentions
// other than by a plain call.
func (index *functionValueIndex) users(decls []scopedDecl) []functionValueUser {
	var users []functionValueUser
	for _, scoped := range decls {
		user := index.mentions(func(visit func(any)) {
			switch n := scoped.Decl.(type) {
			case *ast.ConstDecl, *ast.GlobalDecl:
				fillMayAdoptWalk(reflect.ValueOf(n), visit)
			default:
				for _, fn := range bodyFunctions(n) {
					if fn != nil && fn.Body != nil {
						walkStoreScanNodes(append(slices.Clone(funcScanStmts(fn)), funcDefaultArgStmts(fn)...), visit)
					}
				}
			}
		})
		user.scoped = scoped
		users = append(users, user)
	}
	return users
}

func (index *functionValueIndex) mentions(walk func(visit func(any))) functionValueUser {
	callees, specialized := map[ast.Expr]bool{}, map[ast.Expr]bool{}
	type mention struct {
		expr ast.Expr
		name string
	}
	var mentioned []mention
	walk(func(node any) {
		switch n := node.(type) {
		case *ast.CallExpr:
			callees[n.Func] = true
			if special, ok := n.Func.(*ast.SpecializeExpr); ok && special != nil {
				callees[special.Operand], specialized[special.Operand] = true, true
			}
		case *ast.Ident:
			mentioned = append(mentioned, mention{n, n.Name})
		case *ast.FieldExpr:
			mentioned = append(mentioned, mention{n, n.Field})
		}
	})
	var user functionValueUser
	for _, m := range mentioned {
		var targets []*FuncType
		called := callees[m.expr]
		copied := specialized[m.expr]
		resolved := index.analyzer.exprType(m.expr)
		if resolved == nil {
			targets, copied = index.spelled[lastNameSegment(m.name)], called
		} else if fn, ok := resolved.(*FuncType); ok && fn != nil {
			if targets = []*FuncType{fn}; !index.declared[fn] {
				targets, copied = index.named[fn.Name], called
			}
		}
		if !called {
			user.values = append(user.values, targets...)
		} else if copied {
			user.copies = append(user.copies, targets...)
		}
	}
	return user
}

// restoreInitialRows puts back the row that each unedited function had after its body was
// last analyzed, so that an effect which the update took away does not survive a cycle of
// calls. It changes nothing in the retained state, unlike resetToInitialRows.
func (p *retainedPermissions) restoreInitialRows(a *Analyzer, functions []scopedDecl) {
	for _, scoped := range functions {
		fn := scoped.Decl.(*ast.FuncDecl)
		if p.bodyEdited[fn] || p.summaryReanalyzed[fn] {
			continue
		}
		if row := permissionDeclType(a, scoped); row != nil {
			if start, known := p.initial[row]; known {
				start.restore(row)
			}
		}
	}
}
