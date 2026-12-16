package semantic

import "strings"

// QualifiedNameCandidates lists the global names that a qualified reference
// `Root.rest` can mean when it is written inside namespace, nearest first.
//
// The walk goes outward one module at a time. At each module it first asks
// aliasTarget whether that module declares an alias named Root; if so, the
// alias wins: its target is the last candidate, so the alias hides every outer
// module, every outer alias and the top-level spelling. A name the alias
// target lacks is therefore refused instead of falling back to a same-named
// top-level module. Otherwise the module itself is tried as a prefix
// (`Module.Root.rest`) before moving outward. A name without a dot is returned
// unchanged, since aliases only rename the first segment of a path.
func QualifiedNameCandidates(namespace, qualified string, aliasTarget func(key string) (string, bool)) []string {
	if fullName, isRoot := CutRootSpelling(qualified); isRoot {
		return []string{fullName}
	}
	root, rest, hasRest := strings.Cut(qualified, ".")
	candidates := make([]string, 0, strings.Count(namespace, ".")+3)
	for scope := namespace; ; scope = privateOwnerNamespace(scope) {
		if hasRest && root != "" && aliasTarget != nil {
			if target, found := aliasTarget(joinQualifiedName(scope, root)); found {
				return append(candidates, target+"."+rest)
			}
		}
		if scope == "" {
			break
		}
		candidates = append(candidates, scope+"."+qualified)
	}
	return append(candidates, qualified)
}

// MapModuleAliasTarget looks up one alias key in a finished alias table.
func MapModuleAliasTarget(aliases map[string]string) func(key string) (string, bool) {
	return func(key string) (string, bool) {
		target, found := aliases[key]
		return target, found
	}
}

// moduleAliasAt returns the target of the alias declared under exactly key
// (`Module.Alias`, or `Alias` at the top of the file), resolving aliases whose
// target is still waiting for every module declaration to be known.
func (a *Analyzer) moduleAliasAt(key string) (string, bool) {
	if path, pending := a.moduleAliasPaths[key]; pending {
		return a.resolveModuleAliasPath(path), true
	}
	target, found := a.moduleAliases[key]
	return target, found
}
