package semantic

import "elisacore/src/ast"

// generateTimeFunctionIndex names every function declaration by its qualified name while
// `static generate:` blocks expand. Expansion runs before function symbols are collected,
// yet a `${...}` interpolation may call a static function (docs/18, "Static Declaration
// Generation": the expression must evaluate at compile time). The index lets such a call
// find its callee the way any call does, nearest module first: a runtime function nearer
// than a static one of the same name is the callee, and refuses evaluation.
type generateTimeFunctionIndex struct {
	byName map[string]*ast.FuncDecl
}

func indexGenerateTimeFunctions(decls []scopedDecl) *generateTimeFunctionIndex {
	index := &generateTimeFunctionIndex{byName: make(map[string]*ast.FuncDecl)}
	for _, scoped := range decls {
		if fn, ok := scoped.Decl.(*ast.FuncDecl); ok && fn != nil {
			name := joinQualifiedName(scoped.Namespace, fn.Name)
			if _, seen := index.byName[name]; !seen {
				index.byName[name] = fn
			}
		}
	}
	return index
}

// generateTimeFunction is the declaration a bare call to name means during expansion.
func (a *Analyzer) generateTimeFunction(name string) (*ast.FuncDecl, bool) {
	if a.generateTimeFunctions == nil {
		return nil, false
	}
	for _, candidate := range a.visibleNameCandidates(name) {
		if fn, ok := a.generateTimeFunctions.byName[candidate]; ok {
			return fn, true
		}
	}
	return nil, false
}

// evalGenerateTimeStaticCall evaluates a call to a static function found through the
// generate-time index, binding the arguments as constants and running its body.
func (a *Analyzer) evalGenerateTimeStaticCall(expr *ast.CallExpr, decl *ast.FuncDecl) (ConstValue, bool) {
	if !decl.Static || len(decl.Params) != len(expr.Args) {
		return ConstValue{}, false
	}
	scope := make(map[string]ConstValue, len(decl.Params))
	for i, arg := range expr.Args {
		value, ok := a.evalConstExpr(arg)
		if !ok {
			return ConstValue{}, false
		}
		scope[decl.Params[i].Name] = value
	}
	a.staticCallDepth++
	a.constEvalScopes = append(a.constEvalScopes, scope)
	value, returned, ok := a.evalStaticStmtBlock(decl.Body, true)
	a.constEvalScopes = a.constEvalScopes[:len(a.constEvalScopes)-1]
	a.staticCallDepth--
	if !returned {
		return ConstValue{Kind: ConstUnknown}, decl.ReturnType == nil
	}
	return value, ok
}
