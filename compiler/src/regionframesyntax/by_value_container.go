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
// yield a call that THREADS accepts for the parameter: one that hands it to a callee which returns
// it again, as in `def add(xs: mutable darray[T]) -> darray[T]: push_twice(xs)`. That result lives
// where the parameter's backing lives too, and so does a local that only ever holds such a
// result: `out: mutable darray[T] = push_twice(xs)` followed by `out <- push_twice(out)`.
func ReturnsOnlyParam(stmts []ast.Stmt, name string, threads func(value ast.Expr, name string) bool) bool {
	carriers := carriersOf(stmts, name, threads)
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
		if !carries(UnwrapRegionValue(ret.Value), name, carriers, threads) {
			other = true
		}
		return true
	})
	return returns > 0 && !other
}

// carries reports whether VALUE is the parameter, a local that carries it, or a call that
// threads one of them.
func carries(value ast.Expr, name string, carriers map[string]bool, threads func(ast.Expr, string) bool) bool {
	if yieldsParam(value, name) {
		return true
	}
	for carrier := range carriers {
		if yieldsLocal(value, carrier) {
			return true
		}
	}
	if threads == nil {
		return false
	}
	if threads(value, name) {
		return true
	}
	for carrier := range carriers {
		if threads(value, carrier) {
			return true
		}
	}
	return false
}

// carriersOf names the locals that hold the parameter's storage wherever they are defined:
// every declaration and every assignment of such a local takes the parameter, another carrier
// or a call that threads one. A name with any other definition is left out, as is one that is
// declared without a value.
func carriersOf(stmts []ast.Stmt, name string, threads func(ast.Expr, string) bool) map[string]bool {
	definitions := map[string][]ast.Expr{}
	astprunedscan.WalkPruned(stmts, func(node any) bool {
		switch stmt := node.(type) {
		case *ast.VarDeclStmt:
			if stmt != nil {
				definitions[stmt.Name] = append(definitions[stmt.Name], stmt.Value)
			}
		case *ast.AssignStmt:
			if stmt == nil {
				break
			}
			if target, ok := stmt.Target.(*ast.Ident); ok && target != nil {
				definitions[target.Name] = append(definitions[target.Name], stmt.Value)
			}
		}
		return true
	})
	// The parameter itself may be reassigned to something else; then nothing carries it.
	if values, reassigned := definitions[name]; reassigned {
		for _, value := range values {
			if value == nil || !carries(UnwrapRegionValue(value), name, nil, threads) {
				return nil
			}
		}
	}
	delete(definitions, name)
	carriers := map[string]bool{}
	for grown := true; grown; {
		grown = false
		for local, values := range definitions {
			if carriers[local] {
				continue
			}
			candidate := map[string]bool{local: true}
			for carrier := range carriers {
				candidate[carrier] = true
			}
			all := true
			for _, value := range values {
				if value == nil || !carries(UnwrapRegionValue(value), name, candidate, threads) {
					all = false
					break
				}
			}
			// A local defined only from itself carries nothing.
			if all && definedBeyondItself(values, name, local, carriers, threads) {
				carriers[local] = true
				grown = true
			}
		}
	}
	return carriers
}

// CarrierThreadsParam reports whether a local that carries the parameter is handed to a
// callee that returns it in the region of its own parameter. The parameter then needs a
// region even where the body never passes it to such a callee under its own name.
func CarrierThreadsParam(stmts []ast.Stmt, name string, threads func(value ast.Expr, name string) bool) bool {
	if threads == nil {
		return false
	}
	carriers := carriersOf(stmts, name, threads)
	if len(carriers) == 0 {
		return false
	}
	found := false
	astprunedscan.WalkPruned(stmts, func(node any) bool {
		if found {
			return false
		}
		var value ast.Expr
		switch stmt := node.(type) {
		case *ast.VarDeclStmt:
			if stmt != nil && carriers[stmt.Name] {
				value = stmt.Value
			}
		case *ast.AssignStmt:
			if target, ok := stmt.Target.(*ast.Ident); ok && target != nil && carriers[target.Name] {
				value = stmt.Value
			}
		}
		if value == nil {
			return true
		}
		for carrier := range carriers {
			if threads(UnwrapRegionValue(value), carrier) {
				found = true
			}
		}
		return true
	})
	return found
}

// definedBeyondItself reports whether one of the definitions reaches the parameter or an
// established carrier without going through LOCAL.
func definedBeyondItself(values []ast.Expr, name, local string, carriers map[string]bool, threads func(ast.Expr, string) bool) bool {
	for _, value := range values {
		if carries(UnwrapRegionValue(value), name, carriers, threads) {
			return true
		}
	}
	return false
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

// yieldsLocal reports whether VALUE is the local NAME, or a block expression that ends in it.
// The block may declare the local itself, as a loop expression declares its accumulator
// (`for x in xs |out: mutable darray[T] = start| -> out:`).
func yieldsLocal(value ast.Expr, name string) bool {
	switch e := UnwrapRegionValue(value).(type) {
	case *ast.Ident:
		return e != nil && e.Name == name
	case *ast.ExprBlock:
		return e != nil && yieldsLocal(e.Value, name)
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
