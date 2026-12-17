// Package regionforwardscan collects syntactic forwarding facts used by region inference.
package regionforwardscan

import (
	"elisacore/src/ast"
	"elisacore/src/regionframesyntax"
)

// Scan reports function references, parameter growth, and parameter forwarding
// in the order supplied by walk. The caller owns traversal and visited-node policy.
func Scan(fn *ast.FuncDecl, funcByName map[string]*ast.FuncDecl, growthMethods map[string]bool, walk func([]ast.Stmt, func(any)), trackReferences bool, noteCaller func(*ast.FuncDecl), noteGrowth func(string), noteForward func(string, bool, *ast.FuncDecl, int)) {
	// What is done through a local that stands for a parameter's referent is done to the parameter.
	var parameters map[string]string
	parameterOf := func(name string) (string, bool) {
		if parameters == nil {
			parameters = regionframesyntax.ReferentParameters(fn.Body, fn.Params)
		}
		parameter, ok := parameters[name]
		return parameter, ok
	}
	walk(fn.Body, func(node any) {
		var expr ast.Expr
		switch n := node.(type) {
		case *ast.Ident:
			if trackReferences {
				noteCaller(funcByName[n.Name])
			}
			return
		case *ast.CallExpr:
			if n != nil {
				if field, ok := n.Func.(*ast.FieldExpr); ok && field != nil && growthMethods[field.Field] {
					if id, ok := field.Object.(*ast.Ident); ok && id != nil {
						if parameter, ok := parameterOf(id.Name); ok {
							noteGrowth(parameter)
						}
					}
				}
			}
			expr = n
		case *ast.StructLitExpr:
			expr = n
		default:
			return
		}
		calleeName, _, isCall := ast.PrepassCallShape(expr)
		callee := funcByName[calleeName]
		if !isCall || callee == nil {
			return
		}
		// Each argument is paired with the parameter it binds, by name for a named argument.
		_, args, _ := ast.PrepassCallArgsByParam(expr, callee.Params)
		noteCaller(callee)
		if len(fn.Params) == 0 {
			return
		}
		for argPos, arg := range args {
			if arg == nil {
				continue
			}
			name, isField, ok := regionframesyntax.RegionForwardedParamPath(arg)
			if !ok {
				continue
			}
			if parameter, ok := parameterOf(name); ok {
				noteForward(parameter, isField, callee, argPos)
			}
		}
	})
}
