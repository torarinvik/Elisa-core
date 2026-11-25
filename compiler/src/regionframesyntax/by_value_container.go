package regionframesyntax

import (
	"elisacore/src/ast"
	"elisacore/src/astprunedscan"
)

// RegionlessByValueContainer reports whether a parameter is a darray passed BY VALUE and
// writable (`xs: mutable darray[T]`), with no region written on it, and if so returns the
// container's region slot for stamping and its kind. References and `owned` move-ins are not
// by-value containers here: references have their own inference path. dict and set are left out
// because the backend has no arena-backed growth for them, even in the explicit `@r` form.
func RegionlessByValueContainer(p *ast.ParamDecl) (*string, string, bool) {
	typ := p.Type
	writable := p.Mutable
	if m, ok := typ.(*ast.MutableType); ok && m != nil {
		writable = true
		typ = m.Elem
	}
	builtin, ok := typ.(*ast.BuiltinTypeExpr)
	if !writable || !ok || builtin == nil || builtin.Region != "" {
		return nil, "", false
	}
	if builtin.Name != "darray" {
		return nil, "", false
	}
	return &builtin.Region, builtin.Name, true
}

// RegionlessReturnContainer returns the region slot of a region-less container return type of the
// given kind (`-> darray[T]`), so a build-and-return function can return in its parameter's region.
func RegionlessReturnContainer(fn *ast.FuncDecl, kind string) (*string, bool) {
	if fn.ReturnRegion != "" {
		return nil, false
	}
	builtin, ok := fn.ReturnType.(*ast.BuiltinTypeExpr)
	if !ok || builtin == nil || builtin.Region != "" || builtin.Name != kind {
		return nil, false
	}
	return &builtin.Region, true
}

// ReturnsOnlyParam reports whether the body has at least one return and every return yields the
// named parameter as a bare identifier: the build-and-return idiom
// `def add(xs: mutable darray[T]) -> darray[T]: xs.push(..); xs`. Every path then hands the grown
// header back, so the result lives exactly where the parameter's backing lives.
func ReturnsOnlyParam(stmts []ast.Stmt, name string) bool {
	returns := 0
	other := false
	astprunedscan.WalkPruned(stmts, func(node any) bool {
		if other {
			return false
		}
		ret, ok := node.(*ast.ReturnStmt)
		if !ok || ret == nil {
			return true
		}
		returns++
		if id, ok := UnwrapRegionValue(ret.Value).(*ast.Ident); !ok || id == nil || id.Name != name {
			other = true
		}
		return true
	})
	return returns > 0 && !other
}
