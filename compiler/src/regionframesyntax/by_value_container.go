package regionframesyntax

import (
	"elisacore/src/ast"
	"elisacore/src/astprunedscan"
)

// RegionlessByValueContainer reports whether a parameter is a darray or dstr passed BY VALUE and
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
	if text, ok := typ.(*ast.NamedType); ok && text != nil && writable && text.Name == "dstr" && text.Region == "" {
		return &text.Region, text.Name, true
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
	switch result := containerSuccessType(fn).(type) {
	case *ast.NamedType:
		if result != nil && kind == "dstr" && result.Name == kind && result.Region == "" {
			return &result.Region, true
		}
	case *ast.BuiltinTypeExpr:
		if result != nil && result.Name == kind && result.Region == "" {
			return &result.Region, true
		}
	}
	return nil, false
}

// ReturnsOnlyParam reports whether the body has at least one return and every return yields the
// named parameter, bare or as the value of a block expression: the build-and-return idiom
// `def add(xs: mutable darray[T]) -> darray[T]: xs.push(..); xs`. Every path then hands the grown
// header back, so the result lives exactly where the parameter's backing lives. A return may also
// yield a call that THREADS accepts: one that hands the parameter to a callee which returns it
// again, as in `def add(xs: mutable darray[T]) -> darray[T]: push_twice(xs)`. That result lives
// where the parameter's backing lives too.
func ReturnsOnlyParam(stmts []ast.Stmt, name string, threads func(ast.Expr) bool) bool {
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
		value := UnwrapRegionValue(ret.Value)
		if yieldsParam(value, name) {
			return true
		}
		if threads == nil || !threads(value) {
			other = true
		}
		return true
	})
	return returns > 0 && !other
}

// yieldsParam reports whether VALUE is the parameter NAME itself, or a block expression that ends
// in it: a loop expression that carries the parameter as its accumulator
// (`for x in xs |out| -> out:`) is a block of statements whose value is `out`. A block that
// declares a local of the same name yields that local instead.
func yieldsParam(value ast.Expr, name string) bool {
	switch e := UnwrapRegionValue(value).(type) {
	case *ast.Ident:
		return e != nil && e.Name == name
	case *ast.ExprBlock:
		if e == nil {
			return false
		}
		for _, stmt := range e.Stmts {
			if decl, ok := stmt.(*ast.VarDeclStmt); ok && decl != nil && decl.Name == name {
				return false
			}
		}
		return yieldsParam(e.Value, name)
	}
	return false
}

// ThreadsReturnedContainer follows nested calls only through parameters that
// share the result's container kind and region. A different argument may
// mention the same name without supplying the returned storage.
func ThreadsReturnedContainer(value ast.Expr, name string, functions map[string]*ast.FuncDecl) bool {
	calleeName, _, ok := ast.PrepassCallShape(value)
	if !ok {
		return false
	}
	callee := functions[calleeName]
	if callee == nil || callee.ReturnRegion != "" {
		return false
	}
	returned, ok := callee.ReturnType.(*ast.BuiltinTypeExpr)
	if !ok || returned == nil || returned.Region == "" {
		return false
	}
	_, args, _ := ast.PrepassCallArgsByParam(value, callee.Params)
	for position, argument := range args {
		if argument == nil || position >= len(callee.Params) {
			continue
		}
		parameter := callee.Params[position].Type
		if mutable, ok := parameter.(*ast.MutableType); ok && mutable != nil {
			parameter = mutable.Elem
		}
		container, ok := parameter.(*ast.BuiltinTypeExpr)
		if !ok || container == nil || container.Name != returned.Name || container.Region != returned.Region {
			continue
		}
		source := UnwrapRegionValue(argument)
		if id, ok := source.(*ast.Ident); ok && id != nil && id.Name == name {
			return true
		}
		if ThreadsReturnedContainer(source, name, functions) {
			return true
		}
	}
	return false
}

// An error carries no container. Only the success payload can share the
// parameter's region, and an explicit return region always takes priority.
func containerSuccessType(fn *ast.FuncDecl) ast.TypeExpr {
	if fn.ReturnRegion != "" {
		return nil
	}
	if union, ok := fn.ReturnType.(*ast.ErrorUnionTypeExpr); ok && union != nil {
		return union.Value
	}
	return fn.ReturnType
}
