package semantic

import (
	"elisacore/src/ast"
	"elisacore/src/regionframesyntax"
)

// warnOnByValueGrownContainerParams flags the by-value-grown-container footgun: a function that
// GROWS (push/extend/insert/…) a growable container parameter passed BY VALUE — `def fill(out:
// mutable darray[u8]): out.push(...)`, with no `&`. Growth reallocates the container's header
// (data pointer + count), but a by-value param holds the caller's header by COPY, so every
// appended element lands in the callee's copy and is invisible to the caller — the classic
// "passed the out-param by value" mistake. The by-reference form (`mutable darray[u8]& @r`,
// region inferred — see inferRegionParamsForGrownContainerParams) makes the growth visible.
//
// This is a non-fatal WARNING, not an error: the code is well-typed and the value-copy semantics
// are legal, just almost never what the author intended for a grown container. To stay
// false-positive-free it is suppressed for the two legitimate by-value-growth idioms:
//   - build-and-return (`def build(seed: darray[u8]) -> darray[u8]: seed.push(..); return seed`):
//     the grown copy reaches the caller via the RETURN value, so nothing is lost.
//   - `owned` move-in (`out: owned darray[u8]`): the caller relinquished the container, so it has
//     no header to be surprised about. (Handled in byValueGrownContainerName by excluding OwnedType.)
//
// A `&` reference param is correct usage (growth IS visible) and is likewise excluded.
func (a *Analyzer) warnOnByValueGrownContainerParams(decls []scopedDecl) {
	for _, fn := range collectRegionPolyCandidateFuncs(decls) {
		if fn == nil || len(fn.Body) == 0 {
			continue
		}
		for i := range fn.Params {
			p := &fn.Params[i]
			name, ok := byValueGrownContainerName(p.Type)
			if !ok {
				continue
			}
			if !paramContainerIsGrown(fn.Body, p.Name) {
				continue
			}
			if paramReturnedBare(fn.Body, p.Name) {
				continue // build-and-return idiom: growth reaches the caller via the result
			}
			a.warnf(p.Position, "by-value %s parameter %q is grown but the growth is not visible to the caller (a by-value container copies its header); pass it by reference (`mutable %s&`, region inferred) or return it", name, p.Name, name)
		}
	}
}

// byValueGrownContainerName reports whether a parameter type is a growable container passed BY
// VALUE — and if so its surface name (darray/dict/set/dstr). `mutable` wrappers are peeled (a
// by-value container must be mutable to be grown at all). A `&` reference (growth visible to the
// caller) and an `owned` move-in (caller relinquished it) are both excluded — those are not the
// footgun.
func byValueGrownContainerName(typ ast.TypeExpr) (string, bool) {
	for {
		switch t := typ.(type) {
		case *ast.MutableType:
			typ = t.Elem
		case *ast.OwnedType:
			return "", false
		case *ast.RefType:
			return "", false
		case *ast.BuiltinTypeExpr:
			switch t.Name {
			case "darray", "dict", "set":
				return t.Name, true
			}
			return "", false
		case *ast.NamedType:
			if t.Name == "dstr" {
				return "dstr", true
			}
			return "", false
		default:
			return "", false
		}
	}
}

// paramReturnedBare reports whether the body has a `return param` returning the named parameter as
// a bare identifier — the build-and-return idiom that makes by-value growth observable. Conservative:
// only a bare Ident return counts (a return of a larger expression that happens to embed the param
// is not treated as returning it), so a false negative just re-flags a genuine footgun, never the
// reverse. Scans structurally via reflection, mirroring paramContainerIsGrown.
func paramReturnedBare(stmts []ast.Stmt, name string) bool {
	found := false
	walkPruned(stmts, func(node any) bool {
		if found {
			return false
		}
		if ret, ok := node.(*ast.ReturnStmt); ok && ret != nil {
			if id, ok := ret.Value.(*ast.Ident); ok && id != nil && id.Name == name {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// byValueReturnedGrownContainerParam names the one by-value container parameter of a
// build-and-return function (`def add(xs: mutable darray[T]) -> darray[T]: xs.push(..); xs`)
// whose growth needs a region. The parameter and the return then share an inferred region
// parameter, the `[@r](xs: mutable darray[T] @r) -> darray[T] @r` form a user could write: the
// growth lands in the caller's region instead of this function's own auto region, which is freed
// when the function returns. Only a function without written region parameters, a region-less
// return of the same container kind, and returns that all yield the parameter qualify. A return
// that hands the parameter to a callee which returns it in the same region also yields it.
func (a *Analyzer) byValueReturnedGrownContainerParam(fn *ast.FuncDecl, funcByName map[string]*ast.FuncDecl, permRoots map[string]bool, forwarding regionParamForwarding) string {
	found := ""
	for i := range fn.Params {
		p := &fn.Params[i]
		_, kind, ok := regionframesyntax.RegionlessByValueContainer(p)
		if !ok {
			continue
		}
		if _, ok := regionframesyntax.RegionlessReturnContainer(fn, kind); !ok {
			continue
		}
		threads := func(value ast.Expr) bool {
			calleeName, _, isCall := ast.PrepassCallShape(value)
			callee := funcByName[calleeName]
			if !isCall || callee == nil {
				return false
			}
			_, args, _ := ast.PrepassCallArgsByParam(value, callee.Params)
			return regionframesyntax.ThreadsReturnedContainer(callee, args, p.Name)
		}
		if !regionframesyntax.ReturnsOnlyParam(fn.Body, p.Name, threads) {
			continue
		}
		if !regionframesyntax.ParamContainerGrownNeedingRegion(fn.Body, p.Name, permRoots, containerGrowthMethods, storeRegionRootName) &&
			!a.forwardTargetsRequireRegion(forwarding.direct[p.Name]) {
			continue
		}
		if found != "" {
			return ""
		}
		found = p.Name
	}
	return found
}
