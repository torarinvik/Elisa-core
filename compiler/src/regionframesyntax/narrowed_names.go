package regionframesyntax

import (
	"elisacore/src/ast"
	"elisacore/src/astprunedscan"
)

func peelMutableTypeExpr(typ ast.TypeExpr) ast.TypeExpr {
	for {
		mutable, ok := typ.(*ast.MutableType)
		if !ok || mutable == nil {
			return typ
		}
		typ = mutable.Elem
	}
}

// referenceForm reports whether a parameter's type is a reference, and whether it is an
// optional one (`T&?`).
func referenceForm(typ ast.TypeExpr) (reference, optional bool) {
	for {
		switch t := typ.(type) {
		case *ast.MutableType:
			typ = t.Elem
		case *ast.OwnedType:
			typ = t.Elem
		case *ast.OptionalTypeExpr:
			optional = true
			typ = t.Value
		case *ast.RefType:
			return true, optional || t.State == ast.RefStateNullable
		default:
			return false, optional
		}
	}
}

// IsOptionalBorrow reports whether a parameter's type is an optional reference, `T&?`.
func IsOptionalBorrow(typ ast.TypeExpr) bool {
	reference, optional := referenceForm(typ)
	return reference && optional
}

// NarrowedNames returns the name of PARAM plus every local that stands for the same referent.
// An optional borrow (`edges: mutable darray[T]&?`) is grown only through the name a refinement
// binds, `if edges is e: e.push(x)` or `e = get edges else return`. Any borrow may also have an
// alias (`e: mutable darray[T]& = edges` or `e = edges`), which may have one of its own.
// Growth of such a name is growth of the parameter's container, so it needs the caller's
// region exactly as `edges.push(x)` on a plain borrow does.
func NarrowedNames(stmts []ast.Stmt, param *ast.ParamDecl) map[string]bool {
	names := map[string]bool{param.Name: true}
	byReference, _ := referenceForm(param.Type)
	walkReferentNames(stmts, func(local, source string, typed bool) {
		if names[source] && (typed || byReference) {
			names[local] = true
		}
	})
	return names
}

// ReferentParameters maps the name of each of PARAMS, and every local that stands for its
// referent as in NarrowedNames, to the name of the parameter.
func ReferentParameters(stmts []ast.Stmt, params []ast.ParamDecl) map[string]string {
	parameters, byReference := make(map[string]string, len(params)), make(map[string]bool, len(params))
	for i := range params {
		parameters[params[i].Name] = params[i].Name
		byReference[params[i].Name], _ = referenceForm(params[i].Type)
	}
	walkReferentNames(stmts, func(local, source string, typed bool) {
		parameter, ok := parameters[source]
		if _, declared := parameters[local]; ok && !declared && (typed || byReference[parameter]) {
			parameters[local] = parameter
		}
	})
	return parameters
}

// walkReferentNames reports each local that is declared from a bare name. TYPED says that its
// form alone makes it stand for what that name refers to; an untyped `copy = edges` does so
// only for a borrow, while one of a by-value container is a separate container. A name is
// declared before it is used, so source order gives a chain of any length.
func walkReferentNames(stmts []ast.Stmt, note func(local, source string, typed bool)) {
	noteValue := func(local string, value ast.Expr, typed bool) {
		if id, ok := UnwrapRegionValue(value).(*ast.Ident); ok && id != nil {
			note(local, id.Name, typed)
		}
	}
	astprunedscan.WalkPruned(stmts, func(node any) bool {
		switch n := node.(type) {
		case *ast.OptionalBindExpr:
			if n != nil {
				noteValue(n.Name, n.Value, true)
			}
		case *ast.VarDeclStmt:
			if n != nil {
				if get, ok := n.Value.(*ast.GetExpr); ok && get != nil {
					noteValue(n.Name, get.Value, true)
				}
				_, isReference := peelMutableTypeExpr(n.Type).(*ast.RefType)
				if isReference || n.Type == nil {
					noteValue(n.Name, n.Value, isReference)
				}
			}
		}
		return true
	})
}
