package semantic

import (
	"reflect"
	"strings"

	"elisacore/src/ast"
	"elisacore/src/lexer"
)

// A default argument is copied into every call that leaves its parameter out,
// but it belongs to the function that declares it: `Shared::Mode.High` written
// beside `using Target as Shared` must mean `Target::Mode.High` even when the
// caller sits outside the alias's module, and a bare `STEP` must mean the
// declaring module's own constant whatever the caller calls `STEP`.
// qualifyDefaultArgPaths rewrites the first segment of every name in the default
// to the full name it has where the function is declared, so the caller reads
// the same declaration. Where the caller hides that name too, as a local `STEP`
// hides the top-level one, copyDefaultArg uses its root spelling.

// copyDefaultArg returns the copy of parameter index's default that a call in the
// current scope passes to ft, or nil when the default cannot be copied.
func (a *Analyzer) copyDefaultArg(ft *FuncType, index int) ast.Expr {
	return a.copyDefault(funcTypeExplicitParamDefaultExpr(ft, index), privateOwnerNamespace(ft.Name), nil, ft.ExplicitParamNames)
}

// copyDefault returns a copy of a default declared in namespace with the wildcard
// imports usings, in which every name but params means in the current scope what
// it means there. It returns nil when the default cannot be copied.
func (a *Analyzer) copyDefault(expr ast.Expr, namespace string, usings []string, params []string) ast.Expr {
	copied := cloneDefaultArgExpr(expr)
	if copied == nil {
		return nil
	}
	rewriteDefaultArgPathRoots(copied, params, func(root string) (string, bool) {
		canonical, found := a.declaringFullName(namespace, usings, root)
		if found && a.callerHidesFullName(canonical) {
			return RootSpelling(canonical), true
		}
		return canonical, found
	})
	return copied
}

// callerHidesFullName reports whether fullName, written in the function being
// analyzed, would name something else there: a local, a generic parameter, or a
// declaration of an enclosing module. A default copied into another default is
// analyzed in that one's module but compiled in the function, so both count.
func (a *Analyzer) callerHidesFullName(fullName string) bool {
	root, _, _ := strings.Cut(fullName, ".")
	if _, found := a.lookupLocalSymbol(root); found {
		return true
	}
	if _, found := a.lookupConstParam(root); found {
		return true
	}
	if _, found := a.lookupTypeParam(root); found {
		return true
	}
	namespaces := []string{a.resolutionNamespace()}
	if a.currentFuncType != nil {
		namespaces = append(namespaces, privateOwnerNamespace(a.currentFuncType.Name))
	}
	for _, namespace := range namespaces {
		if nearest, found := a.declaringScopePathRoot(namespace, root); found && nearest != root {
			return true
		}
	}
	return false
}

// qualifyDefaultArgPaths rewrites expr, a default declared in namespace with
// the wildcard imports usings, once it has been checked there.
func (a *Analyzer) qualifyDefaultArgPaths(expr ast.Expr, namespace string, usings []string, params []string) {
	if a == nil || expr == nil {
		return
	}
	rewriteDefaultArgPathRoots(expr, params, func(root string) (string, bool) {
		return a.declaringFullName(namespace, usings, root)
	})
}

// declaringFullName resolves the first segment of a name from namespace, its
// enclosing modules first and its imports last.
func (a *Analyzer) declaringFullName(namespace string, usings []string, root string) (string, bool) {
	if canonical, found := a.declaringScopePathRoot(namespace, root); found {
		return canonical, true
	}
	return a.importedPathRoot(namespace, usings, root)
}

// rewriteDefaultArgPathRoots replaces the first segment of every name in expr by
// what resolve returns for it. Names in params are the function's own parameters
// and stay as written, as do the names the default binds itself, such as a
// lambda's parameters.
func rewriteDefaultArgPathRoots(expr ast.Expr, params []string, resolve func(root string) (string, bool)) {
	shadowed := make(map[string]bool, len(params))
	for _, name := range params {
		shadowed[name] = true
	}
	collectDefaultArgBindings(reflect.ValueOf(expr), shadowed)
	visitDefaultArgPathRoots(reflect.ValueOf(expr), func(path *ast.Ident) {
		root, rest, _ := strings.Cut(path.Name, ".")
		if root == "" || shadowed[root] {
			return
		}
		if canonical, found := resolve(root); found && canonical != root {
			path.Name = joinQualifiedName(canonical, rest)
		}
	})
}

// analyzeCallArgument analyzes the argument a call passes to parameter index of
// ft. The copy of a default is read with the access rights of the module that
// declares it, since it may name what that module keeps private.
func (a *Analyzer) analyzeCallArgument(ft *FuncType, index int, arg ast.Expr, expected Type) (result ast.Expr, actual Type) {
	namespace := privateOwnerNamespace(ft.Name)
	if !a.declaredModules[namespace] || !argumentCopiesDefault(ft, index, arg) {
		return a.analyzeCallLikeValueExpr(arg, expected)
	}
	a.withResolutionContext(namespace, a.currentUsings, func() {
		result, actual = a.analyzeCallLikeValueExpr(arg, expected)
	})
	return result, actual
}

// argumentCopiesDefault reports whether arg is the copy a call made of the
// default of parameter index. The copy keeps the default's source position,
// which no argument written at the call can have.
func argumentCopiesDefault(ft *FuncType, index int, arg ast.Expr) bool {
	if arg == nil || !funcTypeExplicitParamHasDefault(ft, index) {
		return false
	}
	declared := funcTypeExplicitParamDefaultExpr(ft, index)
	return declared != nil && declared.Pos() != (lexer.Pos{}) && declared.Pos() == arg.Pos()
}

// declaringScopePathRoot resolves the first segment of a qualified path from
// namespace, nearest module first: an alias yields its target, and a module,
// type or global declared there yields its full name.
func (a *Analyzer) declaringScopePathRoot(namespace, root string) (string, bool) {
	for scope := namespace; ; scope = privateOwnerNamespace(scope) {
		key := joinQualifiedName(scope, root)
		if target, found := a.moduleAliasAt(key); found {
			return target, true
		}
		if a.declaredModules[key] {
			return key, true
		}
		if _, found := a.namedTypes[key]; found {
			return key, true
		}
		if a.globalScope != nil {
			if _, found := a.globalScope.Lookup(key); found {
				return key, true
			}
		}
		if scope == "" {
			return "", false
		}
	}
}

// importedPathRoot resolves a first segment that no declaration on the
// lexical chain has: a selective import first, then a wildcard import when
// exactly one of usings supplies the name.
func (a *Analyzer) importedPathRoot(namespace string, usings []string, root string) (string, bool) {
	if target, found := a.importAliasAt(namespace, root); found {
		return target, true
	}
	supplied := ""
	for _, usingName := range usings {
		candidate := joinQualifiedName(usingName, root)
		_, isType := a.namedTypes[candidate]
		isGlobal := false
		if a.globalScope != nil {
			_, isGlobal = a.globalScope.Lookup(candidate)
		}
		if (isType || isGlobal) && candidate != supplied {
			if supplied != "" {
				return "", false
			}
			supplied = candidate
		}
	}
	return supplied, supplied != ""
}

// collectDefaultArgBindings adds to names everything a default binds itself:
// lambda parameters, the locals of a lambda body and optional bindings.
func collectDefaultArgBindings(value reflect.Value, names map[string]bool) {
	visitDefaultArgNodes(value, func(node any) bool {
		switch node := node.(type) {
		case *ast.LambdaExpr:
			for _, param := range node.Params {
				names[param.Name] = true
			}
		case *ast.VarDeclStmt:
			names[node.Name] = true
		case *ast.OptionalBindExpr:
			names[node.Name] = true
		}
		return true
	})
}

// visitDefaultArgPathRoots calls visit for every identifier in a default: a
// bare name such as `STEP`, a module path such as `Shared::Mode` (one dotted
// identifier) or the object of a field access such as `Kind` in `Kind.High`.
func visitDefaultArgPathRoots(value reflect.Value, visit func(*ast.Ident)) {
	visitDefaultArgNodes(value, func(node any) bool {
		if ident, isIdent := node.(*ast.Ident); isIdent {
			visit(ident)
			return false
		}
		return true
	})
}

// visitDefaultArgNodes calls enter for every syntax node under value, and
// visits the parts of a node only when enter returns true for it.
func visitDefaultArgNodes(value reflect.Value, enter func(node any) bool) {
	switch value.Kind() {
	case reflect.Interface:
		if !value.IsNil() {
			visitDefaultArgNodes(value.Elem(), enter)
		}
	case reflect.Pointer:
		if !value.IsNil() && enter(value.Interface()) {
			visitDefaultArgNodes(value.Elem(), enter)
		}
	case reflect.Struct:
		if value.Type().PkgPath() != reflect.TypeOf(ast.Ident{}).PkgPath() {
			return
		}
		for index := 0; index < value.NumField(); index++ {
			if value.Type().Field(index).IsExported() {
				visitDefaultArgNodes(value.Field(index), enter)
			}
		}
	case reflect.Slice, reflect.Array:
		for index := 0; index < value.Len(); index++ {
			visitDefaultArgNodes(value.Index(index), enter)
		}
	}
}
