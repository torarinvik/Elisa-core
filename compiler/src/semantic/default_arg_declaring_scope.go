package semantic

import (
	"reflect"
	"strings"

	"elisacore/src/ast"
)

// A default argument is copied into every call that leaves its parameter out,
// but it belongs to the function that declares it: `Shared::Mode.High` written
// beside `using Target as Shared` must mean `Target::Mode.High` even when the
// caller sits outside the alias's module. qualifyDefaultArgPaths rewrites the
// first segment of every qualified path in such a copy to the full name it has
// where the function is declared, so the caller reads the same declaration.

// qualifyDefaultArgPaths rewrites expr, a default declared in namespace with
// the wildcard imports usings. It runs on the declaration once it has been
// checked there, and again on each copy a call makes. Names in params are the
// function's own parameters and stay as written.
func (a *Analyzer) qualifyDefaultArgPaths(expr ast.Expr, namespace string, usings []string, params []string) {
	if a == nil || expr == nil {
		return
	}
	shadowed := make(map[string]bool, len(params))
	for _, name := range params {
		shadowed[name] = true
	}
	visitDefaultArgPathRoots(reflect.ValueOf(expr), false, func(path *ast.Ident) {
		root, rest, _ := strings.Cut(path.Name, ".")
		if shadowed[root] {
			return
		}
		canonical, found := a.declaringScopePathRoot(namespace, root)
		if !found {
			canonical, found = a.importedPathRoot(namespace, usings, root)
		}
		if found && canonical != root {
			path.Name = joinQualifiedName(canonical, rest)
		}
	})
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

// visitDefaultArgPathRoots calls visit for every identifier that starts a
// qualified path: a module path such as `Shared::Mode` (one dotted identifier)
// or the object of a field access such as `Kind` in `Kind.High`. A bare
// identifier elsewhere may be a local binding and is left alone.
func visitDefaultArgPathRoots(value reflect.Value, fieldObject bool, visit func(*ast.Ident)) {
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if value.IsNil() {
			return
		}
		switch node := value.Interface().(type) {
		case *ast.Ident:
			if fieldObject || strings.Contains(node.Name, ".") {
				visit(node)
			}
			return
		case *ast.FieldExpr:
			visitDefaultArgPathRoots(reflect.ValueOf(node.Object), true, visit)
			return
		}
		visitDefaultArgPathRoots(value.Elem(), false, visit)
	case reflect.Struct:
		if value.Type().PkgPath() != reflect.TypeOf(ast.Ident{}).PkgPath() {
			return
		}
		for index := 0; index < value.NumField(); index++ {
			if value.Type().Field(index).IsExported() {
				visitDefaultArgPathRoots(value.Field(index), false, visit)
			}
		}
	case reflect.Slice, reflect.Array:
		for index := 0; index < value.Len(); index++ {
			visitDefaultArgPathRoots(value.Index(index), false, visit)
		}
	}
}
