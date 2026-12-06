package semantic

import "strings"

// A selective import (`from Module import name`, `using Module::name`) counts only in
// the module that declares it and the modules inside it
// (docs/language/types_and_control_flow/imports.md). importAliases is therefore keyed
// by the importing module as well as the imported name: two sibling modules may each
// import their own `build` without conflicting, and neither import reaches the other.
func importAliasKey(scope, name string) string {
	return scope + "\x00" + name
}

// importAliasAt finds the selective import of name visible from namespace: the one
// declared in namespace itself, otherwise the one declared in the nearest enclosing
// module, the top level last.
func (a *Analyzer) importAliasAt(namespace, name string) (string, bool) {
	for scope := namespace; ; scope = enclosingModuleName(scope) {
		if target, ok := a.importAliases[importAliasKey(scope, name)]; ok {
			return target, true
		}
		if scope == "" {
			return "", false
		}
	}
}

// setImportAlias records that scope imports name as target.
func (a *Analyzer) setImportAlias(scope, name, target string) {
	if a.importAliases == nil {
		a.importAliases = make(map[string]string)
	}
	a.importAliases[importAliasKey(scope, name)] = target
	a.visibleAliasGen++
}

// importAliasIn reports scope's own selective import of name, ignoring enclosing modules.
func (a *Analyzer) importAliasIn(scope, name string) (string, bool) {
	target, ok := a.importAliases[importAliasKey(scope, name)]
	return target, ok
}

// enclosingModuleName is the module that directly contains module; "" for a
// top-level module and for the top level itself.
func enclosingModuleName(module string) string {
	if dot := strings.LastIndex(module, "."); dot >= 0 {
		return module[:dot]
	}
	return ""
}

// resolutionNamespace is the lexical module that name lookups currently resolve from.
func (a *Analyzer) resolutionNamespace() string {
	namespace := a.currentNamespace
	if namespace == "" && a.currentFuncType != nil {
		if idx := strings.LastIndex(a.currentFuncType.Name, "."); idx >= 0 {
			namespace = a.currentFuncType.Name[:idx]
		}
	}
	return namespace
}

type resolvedSelectiveImport struct {
	scope  string
	target string
}

// reconcileSelectiveImports reads each selective import's source module once every
// module declaration is known, and records the import for its own module. Two imports
// of one name that are both visible somewhere, because they are written in the same
// module or one in a module around the other, must name the same declaration; the
// later one is refused otherwise. Imports in sibling modules never meet.
func (a *Analyzer) reconcileSelectiveImports(deferredMembers []deferredUsingMember) {
	resolved := make(map[string][]resolvedSelectiveImport)
	for _, deferred := range deferredMembers {
		member := deferred.member
		target := joinQualifiedName(a.resolveUsingPath(deferred.path), member)
		for _, earlier := range resolved[member] {
			if earlier.target == target || !modulesNest(earlier.scope, deferred.scope) {
				continue
			}
			if deferred.isUsing {
				a.errorf(deferred.pos, "conflicting using: %q is already brought in as %q, cannot also bring it as %q", member, earlier.target, target)
			} else {
				a.errorf(deferred.pos, "conflicting import: %q is already imported as %q, cannot also import it as %q", member, earlier.target, target)
			}
			target = earlier.target
			break
		}
		if existing, _ := a.importAliasIn(deferred.scope, member); existing != target && !importWrittenIn(resolved[member], deferred.scope) {
			a.setImportAlias(deferred.scope, member, target)
		}
		resolved[member] = append(resolved[member], resolvedSelectiveImport{scope: deferred.scope, target: target})
	}
}

// importWrittenIn reports whether an earlier import of the name was written in scope.
func importWrittenIn(imports []resolvedSelectiveImport, scope string) bool {
	for _, earlier := range imports {
		if earlier.scope == scope {
			return true
		}
	}
	return false
}

// modulesNest reports whether one of the two modules is the other or lies inside it;
// "" is the top level, which contains every module.
func modulesNest(first, second string) bool {
	return first == second || first == "" || second == "" ||
		strings.HasPrefix(second, first+".") || strings.HasPrefix(first, second+".")
}
